package solarpv

import (
	"errors"
	"math"
)

// Mount holds the panels of an array: a fixed [Panel] or a [Tracker].
type Mount interface {
	// Toward says how the panels stand for a position of the sun. Rows are the
	// rows of the array.
	Toward(sun SunPosition, rows Rows) Stand
	Validate() error
}

// Stand is how the panels of a row stand at one moment. The axis runs along the
// row. Seen along the axis, a positive rotation turns the panels to the right.
type Stand struct {
	Panel                 Panel
	AxisTilt, AxisAzimuth float64 // degrees
	Rotation              float64 // degrees from flat
}

// Toward implements [Mount]. The panel never moves.
func (p Panel) Toward(SunPosition, Rows) Stand {
	return Stand{Panel: p, AxisAzimuth: turn(p.Azimuth - 90), Rotation: p.Tilt}
}

// Validate implements [Mount].
func (p Panel) Validate() error {
	return errors.Join(within("tilt", p.Tilt, 0, 180), within("azimuth", p.Azimuth, 0, 360))
}

// Tracker turns the panels around one axis, so that they follow the sun from east
// to west. With the sun below the horizon it stands flat.
type Tracker struct {
	AxisTilt    float64 // degrees from horizontal, 0 for most
	AxisAzimuth float64 // degrees clockwise from north, 180 or 0 for most
	MaxAngle    float64 // the most that it turns to each side, for example 60 degrees
	// Backtrack turns the panels back when the sun is low, so that the rows do not
	// shade each other. It needs the [Rows] of the array.
	Backtrack bool
}

// Toward implements [Mount].
func (t Tracker) Toward(sun SunPosition, rows Rows) Stand {
	rotation := 0.0
	if sun.ApparentZenith <= 90 {
		rotation = sunAcross(sun, t.AxisTilt, t.AxisAzimuth)
		if t.Backtrack && rows.Cover > 0 {
			// The rows shade each other when less than the width of a row fits
			// between them, seen from the sun.
			gap := math.Abs(cosd(rotation-rows.Slope) / (rows.Cover * cosd(rows.Slope)))
			if gap < 1 {
				rotation -= math.Copysign(math.Acos(gap)/radian, rotation)
			}
		}
		rotation = math.Min(math.Max(rotation, -t.MaxAngle), t.MaxAngle)
	}
	return Stand{Panel: t.turned(rotation), AxisTilt: t.AxisTilt, AxisAzimuth: t.AxisAzimuth, Rotation: rotation}
}

// turned is the direction of the panels after a rotation from flat.
func (t Tracker) turned(rotation float64) Panel {
	// The normal of the panel: to the right of the axis, along it, and up.
	right, along := sind(rotation), cosd(rotation)*sind(t.AxisTilt)
	tilt := math.Acos(math.Min(math.Max(cosd(rotation)*cosd(t.AxisTilt), -1), 1)) / radian
	if right == 0 && along == 0 {
		return Panel{Tilt: tilt, Azimuth: turn(t.AxisAzimuth - 90)}
	}
	return Panel{Tilt: tilt, Azimuth: turn(t.AxisAzimuth + math.Atan2(right, along)/radian)}
}

// Validate implements [Mount].
func (t Tracker) Validate() error {
	return errors.Join(within("tilt of the axis", t.AxisTilt, -89, 89), within("azimuth of the axis", t.AxisAzimuth, 0, 360),
		within("largest angle of the tracker", t.MaxAngle, 0, 180))
}

// sunAcross is the angle of the sun from straight above an axis, in the plane
// across the axis. It is positive to the right.
func sunAcross(sun SunPosition, axisTilt, axisAzimuth float64) float64 {
	flat, up := sind(sun.ApparentZenith), cosd(sun.ApparentZenith)
	along := flat * cosd(sun.Azimuth-axisAzimuth)
	right := flat * sind(sun.Azimuth-axisAzimuth)
	return math.Atan2(right, along*sind(axisTilt)+up*cosd(axisTilt)) / radian
}
