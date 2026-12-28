package solarpv

import (
	"math"
	"time"
)

// SnowMoment is one step of a series for [SnowSlide]. The steps are in order.
type SnowMoment struct {
	Time       time.Time
	Fall       float64 // cm of new snow since the moment before
	Depth      float64 // cm of snow on the ground, below 0 when not known
	Irradiance float64 // total on the panel, W/m²
	Air        float64 // °C
}

// SnowSlide is the model of Marion et al. (2013) of NREL for snow that covers the
// panels and slides down.
type SnowSlide struct {
	Tilt    float64 // of the panels, degrees
	Falls   float64 // cm in an hour that cover the panels, usually 1
	Depth   float64 // cm on the ground, below which the panels are free, usually 1
	Melts   float64 // W/m² for each °C: snow slides when the air is warmer than the irradiance divided by this, usually -80
	Slides  float64 // share of the panel that slides in an hour, for a panel that stands upright, usually 0.197
	Covered float64 // share that is covered before the first moment
}

// UsualSnow has the usual values, for panels without snow at the start.
func UsualSnow(tilt float64) SnowSlide {
	return SnowSlide{Tilt: tilt, Falls: 1, Depth: 1, Melts: -80, Slides: 0.197}
}

// Cover is the share of the panels, from the top edge down to the lowest snow, that is
// covered at each moment.
func (s SnowSlide) Cover(moments []SnowMoment) []float64 {
	cover, out := s.Covered, make([]float64, len(moments))
	for i, m := range moments {
		hours := stepHours(len(moments), i, func(i int) time.Time { return moments[i].Time })
		slide := 0.0
		if i > 0 && m.Air > m.Irradiance/s.Melts {
			slide = s.Slides * sind(s.Tilt) * hours
		}
		known, shallow := m.Depth >= 0, m.Depth < s.Depth
		if m.Fall/hours > s.Falls && !(known && shallow) {
			cover, slide = 1, 0
		}
		if known && shallow {
			slide = 1
		}
		cover = math.Max(cover-slide, 0)
		out[i] = cover
	}
	return out
}

// stepHours is the time since the moment before. The first step is as long as the
// second, and an hour when there is no second.
func stepHours(n, i int, at func(int) time.Time) float64 {
	if n < 2 {
		return 1
	}
	i = max(i, 1)
	return at(i).Sub(at(i - 1)).Hours()
}

// SnowLoss is the share of the DC power that is lost when snow covers a share of the
// panels. Strings is the number of strings that lie above each other along the slope:
// a string with some snow gives nothing.
func SnowLoss(cover float64, strings int) float64 {
	return math.Ceil(cover*float64(strings)) / float64(strings)
}

// SnowMonth is one month for [SnowRack].
type SnowMonth struct {
	Fall       float64 // cm of new snow
	Events     float64 // number of times that it snowed
	Humidity   float64 // relative, percent
	Air        float64 // °C
	Irradiance float64 // on the panel in the whole month, Wh/m²
}

// SnowRack is the model of Townsend and Powers (2011) for the snow loss of a month.
type SnowRack struct {
	Tilt      float64 // of the panels, degrees
	Length    float64 // m along the slope
	LowerEdge float64 // m from the ground to the lower edge
	// Strings is 1 when one string lies along the slope, and 0.75 for more of them.
	Strings float64
}

// Loss is the share of the energy that each month loses. The months are in order. The
// one before the first is taken to be the last, so a whole year fits.
func (r SnowRack) Loss(months []SnowMonth) []float64 {
	const inch, metre, repose = 2.54, 39.37, 40 // cm, inches, and degrees at which snow lies
	deep := func(m SnowMonth) float64 {
		if m.Events <= 0 {
			return 0
		}
		return 0.5 * m.Fall / inch * (1 + 1/math.Max(m.Events, 1))
	}
	out := make([]float64, len(months))
	for i, m := range months {
		snow := deep(months[(i+len(months)-1)%len(months)])/3 + deep(m)*2/3
		free := math.Max(square(r.LowerEdge*metre)-square(snow), 0.1)
		pile := r.Length * metre * snow * cosd(r.Tilt) / free * 2 * sind(repose) / cosd(repose)
		loss := 5.7e4 * snow * square(cosd(r.Tilt)) * (1 - 0.51*math.Exp(-pile)) * m.Humidity / 100 /
			square(m.Air+freezing) / math.Pow(m.Irradiance/1000, 0.67) * r.Strings
		out[i] = math.Min(math.Max(loss, 0), 1)
	}
	return out
}
