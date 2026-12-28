package solarpv

import "math"

// StandardPressure is the pressure at sea level, in Pa.
const StandardPressure = 101325.0

// PressureAt is the pressure of the standard atmosphere at an altitude.
func PressureAt(altitude float64) float64 {
	return 100 * math.Pow((44331.514-altitude)/11880.516, 1/0.1902632)
}

// AirMass is the length of the path of the light through the air, compared with
// a sun that stands straight above, by Kasten and Young (1989). It takes the
// apparent zenith. It is not a number when the sun is below the horizon.
func AirMass(apparentZenith float64) float64 {
	if apparentZenith > 90 {
		return math.NaN()
	}
	return 1 / (cosd(apparentZenith) + 0.50572*math.Pow(6.07995+(90-apparentZenith), -1.6364))
}

// AbsoluteAirMass corrects the air mass for the pressure at the place.
func AbsoluteAirMass(airMass, pressure float64) float64 {
	return airMass * pressure / StandardPressure
}

// ClearnessIndex is the share of the extraterrestrial irradiance that reaches a
// horizontal surface, from 0 to 1.
func ClearnessIndex(global, zenith, extraterrestrial float64) float64 {
	return math.Min(math.Max(global/(extraterrestrial*math.Max(cosd(zenith), 0.065)), 0), 1)
}

// SplitGlobal estimates the direct and diffuse parts of a global horizontal
// irradiance by the model of Erbs, Klein and Duffie (1982). Above a zenith of 87
// degrees all light counts as diffuse.
func SplitGlobal(global, zenith, extraterrestrial float64) Sunlight {
	k := ClearnessIndex(global, zenith, extraterrestrial)
	share := 1 - 0.09*k
	switch {
	case k > 0.8:
		share = 0.165
	case k > 0.22:
		share = 0.9511 - 0.1604*k + 4.388*k*k - 16.638*k*k*k + 12.336*k*k*k*k
	}
	diffuse := share * global
	direct := (global - diffuse) / cosd(zenith)
	if zenith > 87 || global < 0 || direct < 0 {
		return Sunlight{Global: global, Diffuse: global}
	}
	return Sunlight{Global: global, Direct: direct, Diffuse: diffuse}
}
