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
