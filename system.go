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
	Near    Near    // only when something close shades a part of the array
	Back    Back    // only for double-sided panels
	Source  Source  // the modules of the whole array
	Cover   Cover
	Heating Heating
	// Spectrum corrects for the colours of the light. It can be left out.
	Spectrum Spectrum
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
	// Transformer stands after the inverter. It can be left out.
	Transformer Transformer
}

// Weather is the weather at one moment. For a value that is the mean of an hour,
// the time is the middle of that hour.
type Weather struct {
	Time  time.Time
	Light Sunlight
	Air   float64 // °C
	Wind  float64 // m/s
	Water float64 // cm of water in the air above the place, only for a [WaterSpectrum]

	// These can stay 0.
	Infrared float64 // W/m² that the sky sends down, only for [SkyHeating]
	Albedo   float64 // share that the ground reflects now, for example 0.65 with snow
	Dirt     float64 // share of the light that dirt takes, from [SettlingDirt] or [SteadyDirt]
	Snow     float64 // share of the DC power that snow takes, from [SnowLoss]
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
	Panel           Panel           // the direction at this moment
	Shaded          float64         // share of the array without direct light, from 0 to 1
	Irradiance      PanelIrradiance // on the front
	Back            PanelIrradiance // on the back of double-sided panels
	CellIrradiance  float64         // W/m², after the cover, with the useful part of the back
	CellTemperature float64         // °C
	DC              float64         // W, after the losses
	Voltage         float64         // V, 0 when the [Source] does not know it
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
	water := false
	for _, a := range s.Arrays {
		_, needed := a.Spectrum.(interface{ needsWater() })
		water = water || needed
	}
	for i, w := range weather {
		err := w.validate()
		if water && !(w.Water > 0) {
			err = errors.Join(err, errNoWater)
		}
		if err != nil {
			return nil, fmt.Errorf("weather %d: %w", i, err)
		}
	}
	left := 1 - s.Losses.Total()/100
	outputs := make([]Output, len(weather))
	n := len(s.Arrays)
	arrays := make([]ArrayOutput, len(weather)*n)
	inputs := make([]DC, len(weather)*n) // of the inverter
	err := parallel(ctx, len(weather), workers, func(i int) {
		outputs[i] = s.at(weather[i], left, arrays[i*n:(i+1)*n:(i+1)*n], inputs[i*n:(i+1)*n:(i+1)*n])
	})
	if err != nil {
		return nil, err
	}
	return outputs, nil
}

func (s System) at(w Weather, left float64, arrays []ArrayOutput, inputs []DC) Output {
	air := AirAt(s.Place.Altitude, w.Air)
	out := Output{Sun: SunAt(w.Time, s.Place, air), Arrays: arrays}
	extraterrestrial := Extraterrestrial(w.Time)
	albedo := s.Albedo
	if w.Albedo > 0 {
		albedo = w.Albedo
	}
	for i, a := range s.Arrays {
		stand := a.Mount.Toward(out.Sun, a.Rows)
		hidden := a.Horizon.Hides(out.Sun)
		shaded := a.Rows.Shaded(out.Sun, stand)
		if tracker, two := a.Mount.(SunTracker); two {
			shaded = tracker.Shaded(out.Sun, stand)
		}
		if hidden {
			shaded = 1
		}
		ground := albedo * a.Rows.groundLight(out.Sun, stand, w.Light, hidden)
		// side gives the light on a side of the panels, and what of it reaches the
		// cells. The tilt is from the ground.
		side := func(panel Panel, tilt, shaded float64) (light PanelIrradiance, inside float64) {
			diffuse := panel.SkyLight(out.Sun, w.Light, extraterrestrial, s.Sky)
			light = PanelIrradiance{
				Direct: math.Max(w.Light.Direct*panel.Facing(out.Sun), 0) * (1 - shaded),
				// The bright sky around the sun is hidden together with the sun.
				Sky:    math.Max(diffuse.AroundSun*(1-shaded)+(diffuse.Total-diffuse.AroundSun)*a.Rows.skyLeft(tilt), 0),
				Ground: ground * a.Rows.skyView(180-tilt),
			}
			through := a.Cover.Transmits(panel.AngleOfIncidence(out.Sun)) * (1 - a.Rows.Blocked(shaded))
			sky, ground := 1.0, 1.0
			if cover, both := a.Cover.(DiffuseCover); both {
				sky, ground = cover.TransmitsDiffuse(panel.Tilt)
			}
			return light, light.Direct*through + light.Sky*sky + light.Ground*ground
		}
		tilt := a.Rows.tilt(stand)
		light, inside := side(stand.Panel, tilt, shaded)
		// The light of the darkest cells of each group, when something near shades some.
		var lit []float64
		mean := 1.0
		if shaded < 1 {
			lit, mean = a.Near.lit(out.Sun, stand.Panel)
		}
		if lit != nil {
			none, dark := side(stand.Panel, tilt, 1)
			mix := func(all, none float64) float64 { return none + (all-none)*mean }
			light = PanelIrradiance{Direct: mix(light.Direct, none.Direct), Sky: mix(light.Sky, none.Sky), Ground: light.Ground}
			for j, share := range lit {
				lit[j] = dark + (inside-dark)*share
			}
			inside = mix(inside, dark)
			shaded = 1 - (1-shaded)*mean
		}
		warming := light.Total()
		var back PanelIrradiance
		if use := a.Back.use(); use > 0 {
			var behind float64
			back, behind = side(Panel{Tilt: 180 - stand.Panel.Tilt, Azimuth: turn(stand.Panel.Azimuth + 180)}, 180-tilt, shaded)
			inside += behind * use
			for j := range lit {
				lit[j] += behind * use
			}
			warming += back.Total() * use
		}
		warmth := a.Heating.CellTemperature(warming, w.Air, w.Wind)
		if sky, cools := a.Heating.(SkyHeating); cools && w.Infrared > 0 {
			warmth = sky.CellTemperatureUnder(warming, w.Air, w.Wind, w.Infrared)
		}
		keeps := 1 - w.Dirt
		if a.Spectrum != nil {
			keeps *= a.Spectrum.Factor(AbsoluteAirMass(AirMass(out.Sun.ApparentZenith), air.Pressure), w.Water)
		}
		inside *= keeps
		if source, mixes := a.Source.(Strings); mixes && lit != nil {
			for j := range lit {
				lit[j] *= keeps
			}
			point := source.operateMixed(lit, a.Near.Layout.Groups, warmth)
			inputs[i] = DC{Power: point.Power(), Voltage: point.Voltage}
		} else {
			inputs[i] = a.Source.DC(inside, warmth)
		}
		inputs[i].Power *= left * (1 - w.Snow)
		arrays[i] = ArrayOutput{Panel: stand.Panel, Shaded: shaded, Irradiance: light, Back: back,
			CellIrradiance: inside, CellTemperature: warmth, DC: inputs[i].Power, Voltage: inputs[i].Voltage}
		out.DC += inputs[i].Power
	}
	out.AC = s.ac(inputs, w.Air)
	return out
}

// ac is the power after the inverter and the transformer.
func (s System) ac(inputs []DC, air float64) float64 {
	if inverter, warms := s.Inverter.(interface{ ACAt([]DC, float64) float64 }); warms {
		return s.Transformer.Out(inverter.ACAt(inputs, air))
	}
	return s.Transformer.Out(s.Inverter.AC(inputs))
}

// Validate reports every value of the system that is missing or impossible.
func (s System) Validate() error {
	errs := []error{
		within("latitude", s.Place.Latitude, -90, 90), within("longitude", s.Place.Longitude, -180, 180),
		within("altitude", s.Place.Altitude, -500, 9000), within("albedo", s.Albedo, 0, 1), s.Transformer.validate(),
	}
	if s.Inverter == nil {
		errs = append(errs, errors.New("no inverter"))
	} else {
		errs = append(errs, s.Inverter.Validate())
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
		inverter, asks := s.Inverter.(interface{ needsVoltage() bool })
		if _, unknown := a.Source.(interface{ noVoltage() }); unknown && asks && inverter.needsVoltage() {
			errs = append(errs, fmt.Errorf("array %d: the inverter needs a source that knows the voltage", i))
		}
	}
	return errors.Join(errs...)
}

// Validate reports every value of the array that is missing or impossible.
func (a Array) Validate() error {
	errs := []error{a.Rows.Validate(), a.Horizon.Validate(), a.Back.Validate()}
	if a.Back.Share > 0 && a.Rows.Cover == 0 {
		errs = append(errs, errors.New("double-sided panels need the cover of the ground by the rows"))
	}
	if err := a.Near.Validate(); err != nil {
		errs = append(errs, err)
	} else if layout := a.Near.Layout; len(a.Near.Obstacles) > 0 {
		if _, fixed := a.Mount.(Panel); !fixed {
			errs = append(errs, errors.New("shade of near things needs a fixed panel"))
		}
		if s, is := a.Source.(Strings); is && layout.Across*layout.Up != s.Series*s.Parallel {
			errs = append(errs, fmt.Errorf("the layout has %d modules and the strings %d", layout.Across*layout.Up, s.Series*s.Parallel))
		}
	}
	if _, two := a.Mount.(SunTracker); two && a.Rows.Cover > 0 {
		errs = append(errs, errors.New("a tracker with two axes has its own distances instead of rows"))
	}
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
	if a.Spectrum != nil {
		errs = append(errs, a.Spectrum.Validate())
	}
	if a.Cover == nil {
		errs = append(errs, errors.New("no cover"))
	}
	if cover, checks := a.Cover.(interface{ Validate() error }); checks {
		errs = append(errs, cover.Validate())
	}
	if heating, checks := a.Heating.(interface{ Validate() error }); checks {
		errs = append(errs, heating.Validate())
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
		within("air temperature", w.Air, -100, 70), within("wind", w.Wind, 0, 150),
		within("water in the air", w.Water, 0, 20), within("infrared light", w.Infrared, 0, 1000),
		within("albedo", w.Albedo, 0, 1), within("dirt", w.Dirt, 0, 1), within("snow", w.Snow, 0, 1))
}
