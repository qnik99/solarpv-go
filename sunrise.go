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
	day.Sunrise = noon.Add(crossing(-12*time.Hour, 0, before, top, func(d time.Duration) float64 { return above(noon.Add(d)) }))
	day.Sunset = noon.Add(crossing(0, 12*time.Hour, top, after, func(d time.Duration) float64 { return above(noon.Add(d)) }))
	day.Length = day.Sunset.Sub(day.Sunrise)
	return day
}

// crossing finds where a function between two times is 0. The values at both ends
// have different signs. It draws a line between the ends and, when one end stays,
// halves its value, so that both ends close in (the Illinois method).
func crossing(from, to time.Duration, low, high float64, at func(time.Duration) float64) time.Duration {
	middle, last := from, 0
	for range 100 {
		middle = from + time.Duration(low/(low-high)*float64(to-from))
		value := at(middle)
		if math.Abs(value) < 1e-7 || to-from < time.Millisecond {
			break
		}
		if (value < 0) == (low < 0) {
			from, low = middle, value
			if last == 1 {
				high /= 2
			}
			last = 1
		} else {
			to, high = middle, value
			if last == 2 {
				low /= 2
			}
			last = 2
		}
	}
	return middle
}
