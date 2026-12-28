// Package solarpv calculates the output of photovoltaic systems: the position
// of the sun, the sunlight on a tilted panel, the temperature of the cells, the
// voltage and current of modules and strings, the losses and the inverter.
//
// The models are converted from pvlib python 0.16.2 and checked against it.
// This is an independent project; the pvlib project does not endorse it.
//
// Units: angles in degrees, irradiance in W/m², temperature in °C, wind in m/s,
// pressure in Pa, altitude in m, power in W, voltage in V, current in A and
// resistance in Ω. Azimuth runs clockwise from
// north: east is 90 and south is 180.
//
// [System.Run] does the whole calculation. Each step is also available alone.
package solarpv

import "math"

const radian = math.Pi / 180

func sind(angle float64) float64 { return math.Sin(angle * radian) }
func cosd(angle float64) float64 { return math.Cos(angle * radian) }

// turn brings an angle into the range from 0 up to 360.
func turn(angle float64) float64 {
	angle = math.Mod(angle, 360)
	if angle < 0 {
		angle += 360
	}
	return angle
}
