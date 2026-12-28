package solarpv

import (
	"errors"
	"fmt"
	"math"
)

// CurveInverter is an inverter by measured curves, as in PVsyst. [ReadOND] reads one.
type CurveInverter struct {
	// Curves are one curve for all voltages, or several with the lowest voltage first.
	// Between three voltages the power follows a parabola. Below the first and above the
	// last voltage, their curves stay.
	Curves []InverterCurve
	// Limits are the highest AC power for the temperature of the air, the coolest first.
	// The power is on a straight line between them, and stays the same before the first
	// and after the last.
	Limits []PowerLimit
	Start  float64 // W of DC that it needs to start
	Night  float64 // W that it takes from the grid while it does not run
}

// InverterCurve is the AC power for the DC power at one voltage.
type InverterCurve struct {
	Voltage float64         // V of DC, not used for a single curve
	Points  []InverterPoint // the lowest first, from an AC power of 0
}

// InverterPoint is one point of an [InverterCurve], in W.
type InverterPoint struct{ DC, AC float64 }

// PowerLimit is the highest AC power in W at a temperature of the air in °C.
type PowerLimit struct{ Air, AC float64 }

// AC implements [Inverter] for cool air. [System.Run] takes the temperature of the air
// from the weather.
func (i CurveInverter) AC(arrays []DC) float64 { return i.ACAt(arrays, math.Inf(-1)) }

// ACAt is the AC power in W at a temperature of the air in °C.
func (i CurveInverter) ACAt(arrays []DC, air float64) float64 {
	total := 0.0
	for _, array := range arrays {
		total += array.Power
	}
	if !(total >= i.Start && total > 0) {
		return -math.Abs(i.Night)
	}
	ac := 0.0
	for _, array := range arrays {
		if array.Power != 0 {
			ac += array.Power / total * i.power(total, array.Voltage)
		}
	}
	return math.Min(math.Max(ac, 0), i.limit(air))
}

// power is the AC power without a limit, when all DC power has this voltage.
func (i CurveInverter) power(dc, voltage float64) float64 {
	last := len(i.Curves) - 1
	voltage = math.Min(math.Max(voltage, i.Curves[0].Voltage), i.Curves[last].Voltage)
	// Up to three curves around the voltage, with the parabola through them.
	from := 0
	for from+3 <= last && voltage > i.Curves[from+1].Voltage {
		from++
	}
	near := i.Curves[from:min(from+3, last+1)]
	sum := 0.0
	for k, curve := range near {
		weight := 1.0
		for j, other := range near {
			if j != k {
				weight *= (voltage - other.Voltage) / (curve.Voltage - other.Voltage)
			}
		}
		sum += weight * curve.at(dc)
	}
	return sum
}

// at goes on in the same direction after the last point.
func (c InverterCurve) at(dc float64) float64 {
	if dc <= c.Points[0].DC {
		return 0
	}
	k := 1
	for k < len(c.Points)-1 && dc > c.Points[k].DC {
		k++
	}
	low, high := c.Points[k-1], c.Points[k]
	return low.AC + (high.AC-low.AC)*(dc-low.DC)/(high.DC-low.DC)
}

func (i CurveInverter) limit(air float64) float64 {
	before := i.Limits[0]
	for _, limit := range i.Limits {
		if air < limit.Air {
			if before == limit {
				return limit.AC
			}
			return before.AC + (limit.AC-before.AC)*(air-before.Air)/(limit.Air-before.Air)
		}
		before = limit
	}
	return before.AC
}

// Validate implements [Inverter].
func (i CurveInverter) Validate() error {
	errs := []error{notBelow("start of the inverter", i.Start), notBelow("night power of the inverter", i.Night)}
	if len(i.Curves) == 0 || len(i.Limits) == 0 {
		errs = append(errs, errors.New("the inverter needs a curve and a limit of the power"))
	}
	for k, curve := range i.Curves {
		if len(curve.Points) < 2 || curve.Points[0].AC != 0 {
			errs = append(errs, errors.New("a curve of the inverter needs two points or more, the first with an AC power of 0"))
		}
		if k > 0 && !(curve.Voltage > i.Curves[k-1].Voltage) {
			errs = append(errs, fmt.Errorf("the curve for %g V does not come after %g V", curve.Voltage, i.Curves[k-1].Voltage))
		}
		for j, point := range curve.Points {
			errs = append(errs, notBelow("DC power of the inverter", point.DC), within("AC power of the inverter", point.AC, 0, point.DC))
			if j > 0 && !(point.DC > curve.Points[j-1].DC && point.AC >= curve.Points[j-1].AC) {
				errs = append(errs, fmt.Errorf("the point at %g W of the inverter does not come after %g W", point.DC, curve.Points[j-1].DC))
			}
		}
	}
	for k, limit := range i.Limits {
		errs = append(errs, notBelow("limit of the inverter", limit.AC), within("air temperature of a limit", limit.Air, -100, 200))
		if k > 0 && !(limit.Air > i.Limits[k-1].Air) {
			errs = append(errs, fmt.Errorf("the limit at %g °C does not come after %g °C", limit.Air, i.Limits[k-1].Air))
		}
	}
	return errors.Join(errs...)
}

func (i CurveInverter) needsVoltage() bool { return len(i.Curves) > 1 }
