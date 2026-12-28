package solarpv

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"
)

// Life is the time for which [System.Yield] calculates the energy.
type Life struct {
	Years int // for example 25
	// Ageing is the share of the new power that the panels lose in each year, in
	// percent. Measured values are 0.5 to 0.6 in the middle and 0.8 to 0.9 in the mean
	// (Jordan et al. 2016), because some panels age much faster. The loss in the first
	// hours of light is not a part of it, see LightInduced in [Losses].
	Ageing      float64
	Uncertainty Uncertainty
}

// Uncertainty is how far the real energy can be from the calculated one. Each value is
// one standard deviation in percent of the yearly energy. The values must not depend on
// each other.
type Uncertainty struct {
	// These are wrong by the same share in every year.
	Light       float64 // yearly light on the panels, with the one of the weather data
	Horizon     float64
	Rows        float64 // shade between rows
	Soiling     float64
	Reflection  float64
	Rating      float64 // rated power of the modules
	Spectrum    float64
	LowLight    float64 // efficiency in weak light
	Temperature float64
	Mismatch    float64
	Wiring      float64
	Inverter    float64
	Limit       float64 // energy lost at the limit of the power
	Transformer float64
	Other       float64

	// These make a difference that grows by the same amount in every year.
	Ageing float64 // of Ageing in [Life]
	Trend  float64 // slow change of the sunlight

	// YearToYear is the difference between the weather of one year and of a usual year.
	// It is another one in every year, so that it matters less over many years. [Spread]
	// finds it from real years.
	YearToYear float64
}

// UsualUncertainty is the example of Reise et al. (2018), Uncertainties in PV System
// Yield Predictions and Assessments, IEA-PVPS T13-12, table 15. It fitted the yearly
// energy of 26 plants in Germany and Spain. Values for the own place and plant are better.
func UsualUncertainty() Uncertainty {
	return Uncertainty{Light: 2.5, Horizon: 0.5, Rows: 2, Soiling: 0.5, Reflection: 0.5, Rating: 2, Spectrum: 0.5, LowLight: 1.9, Temperature: 1,
		Mismatch: 0.5, Wiring: 0.5, Inverter: 1.5, Limit: 0.5, Transformer: 0.5, Ageing: 0.5, Trend: 0.3, YearToYear: 4.9}
}

// Steady is the part that is the same in every year, all together in percent.
func (u Uncertainty) Steady() float64 {
	return together(u.Light, u.Horizon, u.Rows, u.Soiling, u.Reflection, u.Rating, u.Spectrum, u.LowLight, u.Temperature,
		u.Mismatch, u.Wiring, u.Inverter, u.Limit, u.Transformer, u.Other)
}

// together is the standard deviation of a sum of independent values.
func together(deviations ...float64) float64 {
	sum := 0.0
	for _, d := range deviations {
		sum += d * d
	}
	return math.Sqrt(sum)
}

// Validate reports every value that is missing or impossible.
func (u Uncertainty) Validate() error {
	var errs []error
	for _, value := range []float64{u.Light, u.Horizon, u.Rows, u.Soiling, u.Reflection, u.Rating, u.Spectrum, u.LowLight, u.Temperature,
		u.Mismatch, u.Wiring, u.Inverter, u.Limit, u.Transformer, u.Other, u.YearToYear} {
		errs = append(errs, within("an uncertainty in percent", value, 0, 50))
	}
	return errors.Join(append(errs, within("uncertainty of the ageing", u.Ageing, 0, 5), within("uncertainty of the trend", u.Trend, 0, 5))...)
}

// Yield is the energy of each year with its uncertainty. For a plant with several
// inverters, add their energy year by year.
type Yield struct {
	Energy      []float64 // kWh expected in each year, the first year first
	Uncertainty Uncertainty
}

// Yield calculates the energy of each year of life from the weather of one usual year.
// The weather needs equal steps and must cover the year.
//
// The panels lose power before the inverter: where the inverter limits the power, the
// energy falls more slowly than the panels age. Age in the [Losses] of the system is what
// the panels have lost before the first year. Workers are as in [System.RunParallel].
func (s System) Yield(ctx context.Context, weather []Weather, life Life, workers int) (Yield, error) {
	old := s.Losses.Age
	aged := func(year int) float64 { return old + life.Ageing*middle(year) } // percent
	err := errors.Join(within("years", float64(life.Years), 1, 100), within("ageing in percent a year", life.Ageing, 0, 20), life.Uncertainty.Validate())
	if err == nil && !(aged(life.Years) < 100) {
		err = fmt.Errorf("nothing is left of the panels after %d years", life.Years)
	}
	if err != nil {
		return Yield{}, err
	}
	step, err := yearStep(weather)
	if err != nil {
		return Yield{}, err
	}
	outputs, err := s.RunParallel(ctx, weather, workers)
	if err != nil {
		return Yield{}, err
	}
	// Ageing changes nothing before the losses, so that only the inverter runs again.
	energy := make([]float64, life.Years)
	err = parallelBlocks(ctx, life.Years, 1, workers, func(i int) {
		left := (100 - aged(i+1)) / (100 - old)
		inputs := make([]DC, len(s.Arrays))
		for _, out := range outputs {
			for k, a := range out.Arrays {
				inputs[k] = DC{Power: a.DC * left, Voltage: a.Voltage}
			}
			energy[i] += s.Transformer.Out(s.Inverter.AC(inputs))
		}
		energy[i] *= step.Hours() / 1000
	})
	if err != nil {
		return Yield{}, err
	}
	return Yield{Energy: energy, Uncertainty: life.Uncertainty}, nil
}

// middle is the time from the start to the middle of a year of life, in years.
func middle(year int) float64 { return float64(year) - 0.5 }

// yearStep is the time from one moment to the next, when all of them make a year.
func yearStep(weather []Weather) (time.Duration, error) {
	if len(weather) < 2 {
		return 0, errors.New("the weather is not a whole year")
	}
	step := weather[1].Time.Sub(weather[0].Time)
	if days := step.Hours() * float64(len(weather)) / 24; !(days >= 365 && days <= 366) {
		return 0, fmt.Errorf("the weather has %.1f days and not a whole year", days)
	}
	return step, nil
}

// InYear is the energy in kWh that one year of life reaches or passes with a chance in
// percent: 50 gives the expected energy (P50), 90 the energy that it reaches in 9 of 10
// cases (P90). The first year is 1.
func (y Yield) InYear(year int, chance float64) float64 {
	return y.reached(year, year, chance)
}

// Total is the energy in kWh of the first years together, reached or passed with a
// chance in percent. Good and bad weather balance over the years, so that it is less
// uncertain than one year. It is not the sum of the years with the same chance.
func (y Yield) Total(years int, chance float64) float64 {
	return y.reached(1, years, chance)
}

func (y Yield) reached(from, to int, chance float64) float64 {
	u := y.Uncertainty
	var expected, weather, time float64
	for year := from; year <= to; year++ {
		energy := y.Energy[year-1]
		expected += energy
		weather = math.Hypot(weather, energy*u.YearToYear)
		time += middle(year)
	}
	change := y.Energy[0] * time * math.Hypot(u.Ageing, u.Trend)
	deviation := together(expected*u.Steady(), change, weather) / 100
	return expected - deviation*math.Sqrt2*math.Erfinv(chance/50-1)
}

// Energy is the AC energy of a series with equal steps, in kWh.
func Energy(outputs []Output, step time.Duration) float64 {
	sum := 0.0
	for _, out := range outputs {
		sum += out.AC
	}
	return sum * step.Hours() / 1000
}

// Spread is the mean of several real years, for example of their energy, and the standard
// deviation of one year in percent of the mean, for YearToYear. It needs at least two
// years, and ten or more for a good value. The mean of n years itself has an uncertainty
// of the spread divided by √n, which belongs to Light.
func Spread(years []float64) (mean, percent float64) {
	n := float64(len(years))
	for _, value := range years {
		mean += value / n
	}
	squares := 0.0
	for _, value := range years {
		squares += (value - mean) * (value - mean)
	}
	return mean, math.Sqrt(squares/(n-1)) / mean * 100
}
