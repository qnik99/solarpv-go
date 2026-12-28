package solarpv

import (
	"errors"
	"fmt"
	"math"
)

// Strings are equal modules in series, in a number of equal strings.
type Strings struct {
	Module   ModuleModel
	Series   int // modules in each string
	Parallel int // strings
	// Cable is the resistance of the cables of one string, there and back, in Ω. See
	// [CopperCable]. With it, [Losses] need no share for the wiring on the DC side.
	Cable float64
	// Input is the input of the inverter. Without one, the strings always give
	// their maximum power.
	Input Input
}

// Input is what an inverter, or one of its trackers, takes from its strings. A
// limit of 0 does not apply.
type Input struct {
	MaxVoltage          float64 // V that may never be passed
	TrackLow, TrackHigh float64 // V between which it finds the maximum power
	MaxCurrent          float64 // A that it uses, for all strings together
}

// Validate reports every value that is missing or impossible.
func (s Strings) Validate() error {
	if s.Module == nil {
		return errors.New("the strings have no module")
	}
	return errors.Join(s.Module.Validate(), above("modules in series", float64(s.Series)),
		above("strings in parallel", float64(s.Parallel)), notBelow("resistance of the cables", s.Cable), s.Input.Validate())
}

// Validate reports every value that is impossible.
func (i Input) Validate() error {
	errs := errors.Join(notBelow("highest voltage of the input", i.MaxVoltage),
		notBelow("lowest tracking voltage", i.TrackLow), notBelow("highest tracking voltage", i.TrackHigh),
		notBelow("highest current of the input", i.MaxCurrent))
	if i.TrackHigh > 0 && i.TrackLow > i.TrackHigh {
		errs = errors.Join(errs, fmt.Errorf("lowest tracking voltage %g is above the highest %g", i.TrackLow, i.TrackHigh))
	}
	return errs
}

// Operate is the voltage and current at which the inverter keeps the strings, all
// together.
//
// Outside its tracking range it stays at the end of the range, and it does not
// start when even the open circuit stays below. With too much current it goes to
// a higher voltage.
func (s Strings) Operate(irradiance, cellTemperature float64) Point {
	if !(irradiance > 0) {
		return Point{}
	}
	module := s.Module.At(irradiance, cellTemperature)
	series, parallel := float64(s.Series), float64(s.Parallel)
	module.Series += s.Cable / series // the cable is one more resistance in series
	point := module.MaxPower()
	low, high := s.Input.TrackLow/series, s.Input.TrackHigh/series
	switch {
	case point.Voltage < low:
		point = Point{low, module.CurrentAt(low)}
		if point.Current <= 0 {
			return Point{}
		}
	case high > 0 && point.Voltage > high:
		point = Point{high, module.CurrentAt(high)}
	}
	if limit := s.Input.MaxCurrent / parallel; limit > 0 && point.Current > limit {
		point = Point{module.VoltageAt(limit), limit}
	}
	return Point{point.Voltage * series, point.Current * parallel}
}

// DC implements [Source].
func (s Strings) DC(irradiance, cellTemperature float64) DC {
	point := s.Operate(irradiance, cellTemperature)
	return DC{Power: point.Power(), Voltage: point.Voltage}
}

// CopperCable is the resistance in Ω of a copper cable, there and back, at a
// temperature of the copper in °C. The length is one way in m, the area in mm².
func CopperCable(length, area, temperature float64) float64 {
	return 2 * length / area * 0.01724 * (1 + 0.00393*(temperature-20))
}

// SeriesRange is how many modules a string can have at this input: enough for the
// tracking range when the cells are hottest, and not too many for the highest
// voltage when they are coldest. Both are at 1000 W/m². For the coldest cells,
// take the lowest temperature of the air by day. Without a fitting number, most is
// below fewest.
//
// The electrical rules of a country can ask for more margin than this.
func (i Input) SeriesRange(module ModuleModel, coldest, hottest float64) (fewest, most int, err error) {
	err = errors.Join(module.Validate(), i.Validate(), above("highest voltage of the input", i.MaxVoltage),
		above("lowest tracking voltage", i.TrackLow), within("coldest cell", coldest, -90, 60), within("hottest cell", hottest, coldest, 120))
	if err != nil {
		return 0, 0, err
	}
	fewest = int(math.Ceil(i.TrackLow / module.At(1000, hottest).MaxPower().Voltage))
	most = int(math.Floor(i.MaxVoltage / module.At(1000, coldest).OpenCircuit()))
	return fewest, most, nil
}
