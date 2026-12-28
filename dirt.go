package solarpv

import (
	"math"
	"time"
)

// DirtMoment is one step of a series for [SettlingDirt] and [SteadyDirt]. The steps are
// in order.
type DirtMoment struct {
	Time time.Time
	Rain float64 // mm since the moment before
	// Fine and Coarse are the dust in the air, µg/m³: all grains up to 2.5 µm (PM2.5), and
	// all grains up to 10 µm (PM10). Only SettlingDirt uses them.
	Fine, Coarse float64
}

// SettlingDirt is the model of Coello and Boyle (2019), "HSU": dust in the air settles
// on the panels until rain washes it off.
type SettlingDirt struct {
	Tilt        float64       // of the panels, degrees
	Cleans      float64       // mm of rain that clean the panels
	Within      time.Duration // the time in which that rain falls, usually an hour
	FineSpeed   float64       // m/s at which fine dust settles, usually 0.0009
	CoarseSpeed float64       // m/s for the rest, usually 0.004
}

// UsualSettling has the usual values.
func UsualSettling(tilt, cleans float64) SettlingDirt {
	return SettlingDirt{Tilt: tilt, Cleans: cleans, Within: time.Hour, FineSpeed: 0.0009, CoarseSpeed: 0.004}
}

// Loss is the share of the light that dirt takes at each moment.
func (d SettlingDirt) Loss(moments []DirtMoment) []float64 {
	grams, out := 0.0, make([]float64, len(moments)) // for each m² of panel
	for i, m := range moments {
		seconds := 3600 * stepHours(len(moments), i, func(i int) time.Time { return moments[i].Time })
		grams += (m.Fine*d.FineSpeed + math.Max(m.Coarse-m.Fine, 0)*d.CoarseSpeed) * 1e-6 * seconds * cosd(d.Tilt)
		if rainWithin(moments[:i+1], d.Within) >= d.Cleans {
			grams = 0
		}
		out[i] = 0.3437 * math.Erf(0.17*math.Pow(grams, 0.8473))
	}
	return out
}

// SteadyDirt is the model of Kimber et al. (2006): the loss grows by the same amount
// every day until rain washes the panels.
type SteadyDirt struct {
	PerDay float64       // share of the light, usually 0.0015
	Cleans float64       // mm of rain, more than which clean the panels, usually 6
	Within time.Duration // the time in which that rain falls, usually a day
	Clean  time.Duration // the time after such a rain in which no dirt comes, usually 14 days
	Most   float64       // the largest loss, usually 0.3
	Before float64       // the loss at the first moment
}

// UsualDirt has the usual values, for clean panels at the start.
func UsualDirt() SteadyDirt {
	const day = 24 * time.Hour
	return SteadyDirt{PerDay: 0.0015, Cleans: 6, Within: day, Clean: 14 * day, Most: 0.3}
}

// Loss is the share of the light that dirt takes at each moment. Washed are the times
// at which somebody cleans the panels.
func (d SteadyDirt) Loss(moments []DirtMoment, washed ...time.Time) []float64 {
	loss, out := d.Before, make([]float64, len(moments))
	var rained time.Time
	for i, m := range moments {
		if i > 0 {
			loss += d.PerDay * stepHours(len(moments), i, func(i int) time.Time { return moments[i].Time }) / 24
		}
		if rainWithin(moments[:i+1], d.Within) > d.Cleans {
			rained = m.Time
		}
		if !rained.IsZero() && m.Time.Sub(rained) < d.Clean {
			loss = 0
		}
		for _, wash := range washed {
			if !wash.After(m.Time) && (i == 0 || wash.After(moments[i-1].Time)) {
				loss = 0
			}
		}
		out[i] = math.Min(loss, d.Most)
	}
	return out
}

// rainWithin adds up the rain of the last moments.
func rainWithin(moments []DirtMoment, within time.Duration) float64 {
	last, sum := moments[len(moments)-1].Time, 0.0
	for i := len(moments) - 1; i >= 0 && last.Sub(moments[i].Time) < within; i-- {
		sum += moments[i].Rain
	}
	return sum
}
