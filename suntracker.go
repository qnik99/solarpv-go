package solarpv

import (
	"errors"
	"math"
	"slices"
)

// SunTracker turns the panels around two axes, so that they face the sun. With the
// sun below the horizon it stands flat.
//
// Width, Height, East and North are for a tracker in the middle of a field of equal
// ones on flat ground, and stay 0 for one that stands alone. Then the trackers around
// it take direct light away. The sky light that they hide is not counted.
type SunTracker struct {
	MaxTilt       float64 // the most that it tilts, for example 80 degrees
	Width, Height float64 // of the surface with the panels, m
	East, North   float64 // m from one tracker to the next in each direction
}

// Toward implements [Mount].
func (t SunTracker) Toward(sun SunPosition, _ Rows) Stand {
	if sun.ApparentZenith > 90 {
		return Panel{Azimuth: 180}.Toward(sun, Rows{})
	}
	return Panel{Tilt: math.Min(sun.ApparentZenith, t.MaxTilt), Azimuth: turn(sun.Azimuth)}.Toward(sun, Rows{})
}

// Validate implements [Mount].
func (t SunTracker) Validate() error {
	errs := errors.Join(within("largest tilt of the tracker", t.MaxTilt, 0, 90), notBelow("width of the tracker", t.Width),
		notBelow("height of the tracker", t.Height), notBelow("distance to the east", t.East), notBelow("distance to the north", t.North))
	if t.Width == 0 && t.Height == 0 && t.East == 0 && t.North == 0 {
		return errs
	}
	// Trackers that can turn into each other are a mistake.
	if t.Width == 0 || t.Height == 0 || t.East < t.Width || t.North < t.Width {
		errs = errors.Join(errs, errors.New("a field of trackers needs a width, a height, and distances that are not below the width"))
	}
	return errs
}

type vector [3]float64 // to the east, to the north and up

func (a vector) dot(b vector) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }

func (a vector) plus(b vector, times float64) vector {
	return vector{a[0] + b[0]*times, a[1] + b[1]*times, a[2] + b[2]*times}
}

// toward is the direction to the sun.
func (s SunPosition) toward() vector {
	flat := sind(s.ApparentZenith)
	return vector{flat * sind(s.Azimuth), flat * cosd(s.Azimuth), cosd(s.ApparentZenith)}
}

// axes are the directions of a panel seen from the front: to the right, up along the
// slope, and out of the front.
func (p Panel) axes() (right, up, front vector) {
	sinTilt, cosTilt, sinAzimuth, cosAzimuth := sind(p.Tilt), cosd(p.Tilt), sind(p.Azimuth), cosd(p.Azimuth)
	return vector{-cosAzimuth, sinAzimuth, 0}, vector{-cosTilt * sinAzimuth, -cosTilt * cosAzimuth, sinTilt},
		vector{sinTilt * sinAzimuth, sinTilt * cosAzimuth, cosTilt}
}

// Shaded is the share of the surface in the shade of the other trackers.
func (t SunTracker) Shaded(sun SunPosition, stand Stand) float64 {
	if t.Width == 0 || sun.ApparentZenith >= 90 {
		return 0
	}
	to := sun.toward()
	right, up, front := stand.Panel.axes()
	facing := front.dot(to)
	if facing <= 0 {
		return 0
	}
	// All trackers stand the same way, so each shadow is the surface itself, moved along
	// the light. That comes from above, so each shadow begins at the lower edge. Light that comes over the top of a tracker reaches no further than this.
	reach := t.Height*up[2]*sind(sun.ApparentZenith)/to[2] + t.Width + t.Height
	east, north := int(math.Min(reach/t.East, 40)), int(math.Min(reach/t.North, 40))
	var shadows []shadow
	for i := -east; i <= east; i++ {
		for j := -north; j <= north; j++ {
			other := vector{float64(i) * t.East, float64(j) * t.North, 0}
			along := other.dot(front) / facing
			if along <= 0 { // it stands behind
				continue
			}
			moved := other.plus(to, -along)
			x, y := moved.dot(right), moved.dot(up)
			if math.Abs(x) < t.Width && math.Abs(y) < t.Height {
				shadows = append(shadows, shadow{math.Max(x, 0), t.Width + math.Min(x, 0), t.Height + math.Min(y, 0)})
			}
		}
	}
	// Between two sides of shadows, the highest one counts.
	sides := make([]float64, 0, 2*len(shadows))
	for _, one := range shadows {
		sides = append(sides, one.left, one.right)
	}
	slices.Sort(sides)
	area := 0.0
	for i := 1; i < len(sides); i++ {
		top := 0.0
		for _, one := range shadows {
			if one.left <= sides[i-1] && one.right >= sides[i] {
				top = math.Max(top, one.top)
			}
		}
		area += top * (sides[i] - sides[i-1])
	}
	return area / (t.Width * t.Height)
}

// shadow lies on a surface from left to right and from the lower edge up to the top.
type shadow struct{ left, right, top float64 }
