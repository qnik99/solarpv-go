package solarpv

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"
)

// Array is a group of panels that stand the same way.
type Array struct {
	Mount   Mount
	Rows    Rows    // only for rows that can shade each other
	Horizon Horizon // only when something hides the low sun
	Source  Source  // the modules of the whole array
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
	Panel           Panel   // the direction at this moment
	Shaded          float64 // share of the array without direct light, from 0 to 1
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
// A [Mount], [Source], [Cover] or [Heating] of your own is then called from several
// goroutines at the same time. The ones of this package are safe for that.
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
		stand := a.Mount.Toward(out.Sun, a.Rows)
		hidden := a.Horizon.Hides(out.Sun)
		shaded := a.Rows.Shaded(out.Sun, stand)
		if hidden {
			shaded = 1
		}
		sky := stand.Panel.SkyLight(out.Sun, w.Light, extraterrestrial, s.Sky)
		tilt := a.Rows.tilt(stand)
		light := PanelIrradiance{
			Direct: math.Max(w.Light.Direct*stand.Panel.Facing(out.Sun), 0) * (1 - shaded),
			// The bright sky around the sun is hidden together with the sun.
			Sky: math.Max(sky.AroundSun*(1-shaded)+(sky.Total-sky.AroundSun)*a.Rows.skyLeft(tilt), 0),
			// The ground is as bright everywhere, so its light depends only on the view.
			Ground: s.Albedo * a.Rows.groundLight(out.Sun, stand, w.Light, hidden) * a.Rows.skyView(180-tilt),
		}
		inside := light.Direct*(1-a.Rows.Blocked(shaded))*a.Cover.Transmits(stand.Panel.AngleOfIncidence(out.Sun)) + light.Diffuse()
		warmth := a.Heating.CellTemperature(light.Total(), w.Air, w.Wind)
		arrays[i] = ArrayOutput{Panel: stand.Panel, Shaded: shaded, Irradiance: light, CellIrradiance: inside, CellTemperature: warmth,
			DC: a.Source.DC(inside, warmth) * left}
		out.DC += arrays[i].DC
	}
	out.AC = s.Inverter.AC(out.DC)
	return out
}

// Validate reports every value of the system that is missing or impossible.
func (s System) Validate() error {
	errs := []error{
		within("latitude", s.Place.Latitude, -90, 90), within("longitude", s.Place.Longitude, -180, 180),
		within("altitude", s.Place.Altitude, -500, 9000), within("albedo", s.Albedo, 0, 1),
		above("DC limit of the inverter", s.Inverter.DCLimit),
		above("nominal efficiency of the inverter", s.Inverter.Nominal),
		above("reference efficiency of the inverter", s.Inverter.Reference),
	}
	if !s.Sky.known() {
		errs = append(errs, fmt.Errorf("%s is not a sky model", s.Sky))
	}
	for _, loss := range s.Losses.all() {
		errs = append(errs, within("a loss in percent", loss, -100, 100))
	}
	if len(s.Arrays) == 0 {
		errs = append(errs, errors.New("the system has no arrays"))
	}
	for i, a := range s.Arrays {
		if err := a.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("array %d: %w", i, err))
		}
	}
	return errors.Join(errs...)
}

// Validate reports every value of the array that is missing or impossible.
func (a Array) Validate() error {
	errs := []error{a.Rows.Validate(), a.Horizon.Validate()}
	if a.Mount == nil {
		errs = append(errs, errors.New("no mount"))
	} else {
		errs = append(errs, a.Mount.Validate())
	}
	if a.Source == nil {
		errs = append(errs, errors.New("no source"))
	} else {
		errs = append(errs, a.Source.Validate())
	}
	if a.Cover == nil {
		errs = append(errs, errors.New("no cover"))
	}
	if a.Heating == nil {
		errs = append(errs, errors.New("no heating model"))
	}
	return errors.Join(errs...)
}

func (w Weather) validate() error {
	if w.Time.IsZero() {
		return errors.New("no time")
	}
	return errors.Join(within("global irradiance", w.Light.Global, 0, 2000),
		within("direct irradiance", w.Light.Direct, 0, 2000), within("diffuse irradiance", w.Light.Diffuse, 0, 2000),
		within("air temperature", w.Air, -100, 70), within("wind", w.Wind, 0, 150))
}
