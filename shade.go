package solarpv

import (
	"errors"
	"fmt"
	"math"
)

// Rows says how the rows of an array stand behind each other. Without it, an array
// is one row that nothing shades. Every row counts as one in the middle of many, so
// a small array loses a little less in reality.
type Rows struct {
	// Cover is the width of the panels of a row divided by the distance from row to
	// row, measured flat. It is also called the ground coverage ratio.
	Cover float64
	// Slope is how much the ground falls toward the side that fixed panels face, or
	// to the right of the axis of a tracker, in degrees. [Ground.Along] gives it.
	Slope float64
	// Shade on a few cells stops the whole group of cells that shares a bypass
	// diode. BlocksUp is the number of such groups above each other over the width
	// of a row, and BlocksBeside those next to each other in a module. With 0, the
	// power falls only with the shaded area, as it does for thin film.
	BlocksUp, BlocksBeside int
}

// Shaded is the share of a row that the next row shades, from 0 to 1. It counts
// only for direct light.
func (r Rows) Shaded(sun SunPosition, stand Stand) float64 {
	if r.Cover == 0 {
		return 0
	}
	across := sunAcross(sun, stand.AxisTilt, stand.AxisAzimuth)
	shaded := 1 - cosd(across-r.Slope)/(r.Cover*cosd(r.Slope)*math.Abs(cosd(stand.Rotation-across)))
	// A tracker that turns back leaves no shade. Rounding must not make some.
	if !(shaded > 1e-9) {
		return 0
	}
	return math.Min(shaded, 1)
}

// The rows count as endless and even, which makes the light between them exact
// geometry: every formula below follows from lengths of strings between the edges
// (Hottel). The height of the panels above the ground then has no effect.

// skyView is how much of an even sky a side of a row sees, on average, from 0 to 1.
// The tilt is from the ground, from 0 to 180 degrees. What it sees of the ground
// between the rows is skyView of 180 minus the tilt.
func (r Rows) skyView(tilt float64) float64 {
	if r.Cover == 0 {
		return (1 + cosd(tilt)) / 2
	}
	distance := 1 / (r.Cover * cosd(r.Slope)) // from row to row along the ground, in widths of a row
	return (1 + distance - math.Sqrt(math.Max(distance*distance-2*distance*cosd(tilt)+1, 0))) / 2
}

// skyLeft is the share of the diffuse light of the sky that the next row leaves.
func (r Rows) skyLeft(tilt float64) float64 {
	alone := (1 + cosd(tilt)) / 2
	if r.Cover == 0 || near(alone, 0) {
		return 1
	}
	return r.skyView(tilt) / alone
}

// tilt is the angle between the panels and the ground.
func (r Rows) tilt(stand Stand) float64 { return math.Abs(stand.Rotation - r.Slope) }

// groundLight is the light that reaches the ground between the rows, on average, in
// W/m². A hidden sun gives none of its direct light.
func (r Rows) groundLight(sun SunPosition, stand Stand, light Sunlight, hidden bool) float64 {
	direct := math.Max(light.Global-light.Diffuse, 0)
	sky, shade := 1.0, 0.0
	if r.Cover > 0 {
		cover := r.Cover * cosd(r.Slope)
		sky = 1 - cover*(r.skyView(r.tilt(stand))+r.skyView(180-r.tilt(stand)))
		across := sunAcross(sun, stand.AxisTilt, stand.AxisAzimuth)
		shade = math.Min(math.Abs(cosd(stand.Rotation-across)/cosd(across-r.Slope))*cover, 1)
	}
	if hidden {
		shade = 1
	}
	return light.Global - direct*shade - light.Diffuse*(1-sky)
}

// Blocked is the share of the direct light on the parts without shade that is lost
// too, because their cells are in one group with shaded cells: the model of
// Martínez-Moreno et al. (2010).
func (r Rows) Blocked(shaded float64) float64 {
	if r.BlocksUp <= 0 {
		return 0
	}
	beside := max(r.BlocksBeside, 1)
	return math.Ceil(shaded*float64(r.BlocksUp)) * float64(beside) / float64(1+r.BlocksUp*beside)
}

// Validate reports every value that is impossible.
func (r Rows) Validate() error {
	return errors.Join(within("cover of the ground", r.Cover, 0, 1), within("slope across the rows", r.Slope, -60, 60),
		notBelow("number of blocks above each other", float64(r.BlocksUp)), notBelow("number of blocks beside each other", float64(r.BlocksBeside)))
}

// Back is the back of double-sided panels. It needs the [Rows] of the array, because
// the panels take light away from the ground that the back sees.
type Back struct {
	// Share is the power of the back under the same light as the front, from 0 to 1,
	// also called the bifaciality. It is 0 for panels with one side.
	Share float64
	// Loss is the share of the light on the back that is lost: to the mount and the
	// cables behind the panels, and because the light there is uneven. For example 0.05.
	Loss float64
}

// use is the share of the light on the back that counts as light on the front.
func (b Back) use() float64 { return b.Share * (1 - b.Loss) }

// Validate reports every value that is impossible.
func (b Back) Validate() error {
	return errors.Join(within("share of the back", b.Share, 0, 1), within("loss of the back as a share", b.Loss, 0, 1))
}

// Ground is sloping ground. The azimuth is the direction in which it falls.
type Ground struct {
	Tilt, Azimuth float64 // degrees
}

// Along gives the tilt of an axis that lies on the ground, for [Tracker], and the
// slope across it, for [Rows]. For fixed panels, the axis is 90 degrees less than
// their azimuth.
func (g Ground) Along(axisAzimuth float64) (axisTilt, slope float64) {
	turned := axisAzimuth - g.Azimuth
	axisTilt = math.Atan(cosd(turned)*math.Tan(g.Tilt*radian)) / radian
	// The normal of the ground, seen from the axis: to the right and up.
	right := -sind(turned) * sind(g.Tilt)
	return axisTilt, math.Asin(math.Min(math.Max(right, -1), 1)) / radian
}

// Horizon is what hides the low sun from a whole array: hills, trees or buildings.
// Between two points it runs straight. The azimuths must rise.
type Horizon []HorizonPoint

// HorizonPoint is one point of a [Horizon], seen from the array.
type HorizonPoint struct {
	Azimuth   float64 // degrees clockwise from north
	Elevation float64 // degrees above flat
}

// Elevation is the height of the horizon in a direction, in degrees.
func (h Horizon) Elevation(azimuth float64) float64 {
	if len(h) == 0 {
		return 0
	}
	azimuth = turn(azimuth)
	before, after := h[len(h)-1], h[0] // around north
	before.Azimuth -= 360
	for _, point := range h {
		if point.Azimuth > azimuth {
			after = point
			break
		}
		before = point
	}
	if after.Azimuth <= before.Azimuth {
		after.Azimuth += 360
	}
	return before.Elevation + (after.Elevation-before.Elevation)*(azimuth-before.Azimuth)/(after.Azimuth-before.Azimuth)
}

// Hides says whether the sun stands behind the horizon.
func (h Horizon) Hides(sun SunPosition) bool {
	return len(h) > 0 && sun.ApparentElevation < h.Elevation(sun.Azimuth)
}

// Validate reports every value that is impossible.
func (h Horizon) Validate() error {
	var errs []error
	for i, point := range h {
		errs = append(errs, within("azimuth of the horizon", point.Azimuth, 0, 360), within("elevation of the horizon", point.Elevation, 0, 90))
		if i > 0 && !(point.Azimuth > h[i-1].Azimuth) {
			errs = append(errs, fmt.Errorf("azimuth %g of the horizon does not come after %g", point.Azimuth, h[i-1].Azimuth))
		}
	}
	if len(h) > 1 && h[len(h)-1].Azimuth-h[0].Azimuth >= 360 {
		errs = append(errs, errors.New("the horizon has both 0 and 360 degrees"))
	}
	return errors.Join(errs...)
}
