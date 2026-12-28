package solarpv

import (
	"math"
	"time"
)

// sunriseElevation is where the centre of the sun stands without refraction when its
// upper edge appears.
const sunriseElevation = -0.8333

// Day is the time between sunrise and sunset. When the sun does not rise or does not
// set, Sunrise and Sunset are the zero time and Length is 0 or 24 hours.
type Day struct {
	Sunrise, Noon, Sunset time.Time
	Length                time.Duration
}

// DayAt is the day of a place on the date of t, in the time zone of t, for a flat
// horizon. At Noon the sun is due south or due north.
func DayAt(t time.Time, place Place) Day {
	year, month, date := t.Date()
	noon := time.Date(year, month, date, 12, 0, 0, 0, t.Location())
	for range 3 {
		utc := noon.UTC()
		minutes := utc.Sub(utc.Truncate(24*time.Hour)).Minutes() + 4*place.Longitude + SunAt(noon, place, Air{}).EquationOfTime - 720
		minutes -= 1440 * math.Round(minutes/1440) // the nearest noon
		noon = noon.Add(-time.Duration(minutes * float64(time.Minute)))
	}
	day := Day{Noon: noon}
	above := func(t time.Time) float64 { return SunAt(t, place, Air{}).Elevation - sunriseElevation }
	top, before, after := above(noon), above(noon.Add(-12*time.Hour)), above(noon.Add(12*time.Hour))
	switch {
	case top <= 0:
		return day
	case before >= 0 || after >= 0:
		day.Length = 24 * time.Hour
		return day
	}
	later := func(hours float64) time.Time { return noon.Add(time.Duration(hours * float64(time.Hour))) }
	at := func(hours float64) float64 { return above(later(hours)) }
	const millisecond = 1.0 / 3.6e6
	day.Sunrise = later(root(-12, 0, before, top, millisecond, at))
	day.Sunset = later(root(0, 12, top, after, millisecond, at))
	day.Length = day.Sunset.Sub(day.Sunrise)
	return day
}
