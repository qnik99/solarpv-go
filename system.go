package solarpv

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"
)

// Array is a group of panels with one direction.
type Array struct {
	Panel   Panel
	Module  Module // the power of the whole array
	Cover   Cover
	Heating Heating
}

// System is one inverter with its arrays. Add the results of several systems for
// a plant with several inverters.
type System struct {
	Place    Place
	Albedo   float64 // share of the light that the ground reflects, for example 0.2
	Sky      SkyModel
	Arrays   []Array
	Losses   Losses // on the DC side
	Inverter Inverter
}

// Weather is the weather at one moment. For a value that is the mean of an hour,
// the time is the middle of that hour.
type Weather struct {
	Time  time.Time
	Light Sunlight
	Air   float64 // °C
	Wind  float64 // m/s
}

// Output is what a system does at one moment.
type Output struct {
	Sun    SunPosition
	Arrays []ArrayOutput
	DC     float64 // W into the inverter, after the losses
	AC     float64 // W
}

// ArrayOutput is what one array does at one moment.
type ArrayOutput struct {
	Irradiance      PanelIrradiance
	CellIrradiance  float64 // W/m², after the cover
	CellTemperature float64 // °C
	DC              float64 // W, after the losses
}

// Run calculates the output for each moment. It refuses a system or weather with
// a missing or impossible value, and never counts such a value as zero.
//
// Many goroutines can run the same system at the same time, as long as none of
// them changes it.
func (s System) Run(weather []Weather) ([]Output, error) {
	return s.RunParallel(context.Background(), weather, 1)
}

// RunParallel gives the same results as [System.Run], spread over several
// goroutines. With 0 workers it uses as many as Go runs at once. It stops early,
// with the error of the context, when the context ends.
//
// A [Cover] or [Heating] of your own is then called from several goroutines at
// the same time. The ones of this package are safe for that.
func (s System) RunParallel(ctx context.Context, weather []Weather, workers int) ([]Output, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	for i, w := range weather {
		if err := w.validate(); err != nil {
			return nil, fmt.Errorf("weather %d: %w", i, err)
		}
	}
	left := 1 - s.Losses.Total()/100
	outputs := make([]Output, len(weather))
	n := len(s.Arrays)
	arrays := make([]ArrayOutput, len(weather)*n)
	err := parallel(ctx, len(weather), workers, func(i int) {
		outputs[i] = s.at(weather[i], left, arrays[i*n:(i+1)*n:(i+1)*n])
	})
	if err != nil {
		return nil, err
	}
	return outputs, nil
}

func (s System) at(w Weather, left float64, arrays []ArrayOutput) Output {
	out := Output{Sun: SunAt(w.Time, s.Place, AirAt(s.Place.Altitude, w.Air)), Arrays: arrays}
	extraterrestrial := Extraterrestrial(w.Time)
	for i, a := range s.Arrays {
		light := a.Panel.Irradiance(out.Sun, w.Light, extraterrestrial, s.Albedo, s.Sky)
		inside := light.Direct*a.Cover.Transmits(a.Panel.AngleOfIncidence(out.Sun)) + light.Diffuse()
		warmth := a.Heating.CellTemperature(light.Total(), w.Air, w.Wind)
		arrays[i] = ArrayOutput{Irradiance: light, CellIrradiance: inside, CellTemperature: warmth,
			DC: a.Module.DC(inside, warmth) * left}
		out.DC += arrays[i].DC
	}
	out.AC = s.Inverter.AC(out.DC)
	return out
}

// Validate reports every value of the system that is missing or impossible.
func (s System) Validate() error {
	var errs []error
	check := func(name string, value, low, high float64) {
		if !(value >= low && value <= high) { // also refuses a value that is not a number
			errs = append(errs, fmt.Errorf("%s is %g, not between %g and %g", name, value, low, high))
		}
	}
	positive := func(name string, value float64) {
		if !(value > 0) || math.IsInf(value, 0) {
			errs = append(errs, fmt.Errorf("%s is %g, not above 0", name, value))
		}
	}
	check("latitude", s.Place.Latitude, -90, 90)
	check("longitude", s.Place.Longitude, -180, 180)
	check("altitude", s.Place.Altitude, -500, 9000)
	check("albedo", s.Albedo, 0, 1)
	if !s.Sky.known() {
		errs = append(errs, fmt.Errorf("%s is not a sky model", s.Sky))
	}
	for _, loss := range s.Losses.all() {
		check("a loss in percent", loss, -100, 100)
	}
	positive("DC limit of the inverter", s.Inverter.DCLimit)
	positive("nominal efficiency of the inverter", s.Inverter.Nominal)
	positive("reference efficiency of the inverter", s.Inverter.Reference)
	if len(s.Arrays) == 0 {
		errs = append(errs, errors.New("the system has no arrays"))
	}
	for i, a := range s.Arrays {
		name := fmt.Sprintf("array %d: ", i)
		check(name+"tilt", a.Panel.Tilt, 0, 180)
		check(name+"azimuth", a.Panel.Azimuth, 0, 360)
		positive(name+"power of the module", a.Module.Power)
		// A data sheet gives percent. -0.35% for each °C is -0.0035 here.
		check(name+"temperature coefficient as a share for each °C", a.Module.Temperature, -0.02, 0.02)
		check(name+"low light correction", a.Module.LowLight, -1, 1)
		if a.Cover == nil {
			errs = append(errs, errors.New(name+"no cover"))
		}
		if a.Heating == nil {
			errs = append(errs, errors.New(name+"no heating model"))
		}
	}
	return errors.Join(errs...)
}

func (w Weather) validate() error {
	if w.Time.IsZero() {
		return errors.New("no time")
	}
	for _, v := range [...]struct {
		name      string
		value     float64
		low, high float64
	}{
		{"global irradiance", w.Light.Global, 0, 2000},
		{"direct irradiance", w.Light.Direct, 0, 2000},
		{"diffuse irradiance", w.Light.Diffuse, 0, 2000},
		{"air temperature", w.Air, -100, 70},
		{"wind", w.Wind, 0, 150},
	} {
		if !(v.value >= v.low && v.value <= v.high) {
			return fmt.Errorf("%s is %g, not between %g and %g", v.name, v.value, v.low, v.high)
		}
	}
	return nil
}
