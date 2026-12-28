package solarpv

import (
	"errors"
	"fmt"
	"math"
)

// Near is what stands close to an array and shades a part of it, for example a chimney
// or a tree. It needs a fixed [Panel].
//
// [Strings] then lose more than the shaded share, because modules in series share one
// current: each group of cells gives what its darkest cell can, or its bypass diode
// takes the current past it. Other sources lose in proportion to the shade. Only direct
// light is lost, and the bright sky around the sun.
type Near struct {
	Layout    Layout
	Obstacles []Obstacle
}

// Layout is how the modules of an array lie, seen from the front. The strings take the
// modules one after the other: from left to right, and from the lowest row up.
type Layout struct {
	Across, Up    int     // modules beside each other, and above each other
	Width, Height float64 // of one module, sideways and along the slope, m
	// Groups is the number of cell groups with a bypass diode in each module, usually 3.
	// They lie side by side along the long side of the module.
	Groups int
}

// Obstacle is a thing that hides the sun. All places are in m from the middle of the
// array: to the east, to the north, and up.
type Obstacle interface {
	// Hides is the share of the light that is lost on the way from a point to the sun.
	// Toward has a length of 1.
	Hides(from, toward [3]float64) float64
	Validate() error
}

// Box is an [Obstacle] with flat sides: a chimney, a wall or a building.
type Box struct {
	East, North  float64 // of its middle, m
	Bottom, Top  float64 // m above the middle of the array, or below when negative
	Width, Depth float64 // m
	Azimuth      float64 // of the depth, degrees clockwise from north
}

// Post is a round [Obstacle]: a tree, a pole or a pipe.
type Post struct {
	East, North float64 // of its middle, m
	Bottom, Top float64 // m above the middle of the array, or below when negative
	Radius      float64 // m
	Through     float64 // share of the light that gets through, for example 0.3 for a tree
}

// Hides implements [Obstacle].
func (b Box) Hides(from, toward [3]float64) float64 {
	sin, cos := sind(b.Azimuth), cosd(b.Azimuth)
	east, north := from[0]-b.East, from[1]-b.North
	enter, leave := 0.0, math.Inf(1)
	for _, side := range [3][4]float64{
		{east*cos - north*sin, toward[0]*cos - toward[1]*sin, -b.Width / 2, b.Width / 2},
		{east*sin + north*cos, toward[0]*sin + toward[1]*cos, -b.Depth / 2, b.Depth / 2},
		{from[2], toward[2], b.Bottom, b.Top},
	} {
		enter, leave = between(side[0], side[1], side[2], side[3], enter, leave)
	}
	if enter < leave {
		return 1
	}
	return 0
}

// Hides implements [Obstacle].
func (p Post) Hides(from, toward [3]float64) float64 {
	east, north := from[0]-p.East, from[1]-p.North
	// Where the way crosses the circle of the post, seen from above.
	a := toward[0]*toward[0] + toward[1]*toward[1]
	b := east*toward[0] + north*toward[1]
	c := east*east + north*north - p.Radius*p.Radius
	root := b*b - a*c
	enter, leave := 0.0, math.Inf(1)
	if a > 0 {
		if root <= 0 {
			return 0
		}
		enter, leave = math.Max(0, (-b-math.Sqrt(root))/a), (-b+math.Sqrt(root))/a
	} else if c >= 0 {
		return 0
	}
	if enter, leave = between(from[2], toward[2], p.Bottom, p.Top, enter, leave); enter < leave {
		return 1 - p.Through
	}
	return 0
}

// between keeps the part of a way on which start + speed × way lies from low to high.
func between(start, speed, low, high, enter, leave float64) (float64, float64) {
	if speed == 0 {
		if start <= low || start >= high {
			return 1, 0
		}
		return enter, leave
	}
	first, second := (low-start)/speed, (high-start)/speed
	return math.Max(enter, math.Min(first, second)), math.Min(leave, math.Max(first, second))
}

// Validate implements [Obstacle].
func (b Box) Validate() error {
	return errors.Join(b.place(), above("width of a box", b.Width), above("depth of a box", b.Depth), within("azimuth of a box", b.Azimuth, 0, 360))
}

// Validate implements [Obstacle].
func (p Post) Validate() error {
	return errors.Join(Box{East: p.East, North: p.North, Bottom: p.Bottom, Top: p.Top}.place(), above("radius of a post", p.Radius),
		within("light through a post", p.Through, 0, 1))
}

func (b Box) place() error {
	const far = 10000
	errs := errors.Join(within("place of an obstacle to the east", b.East, -far, far), within("place of an obstacle to the north", b.North, -far, far),
		within("bottom of an obstacle", b.Bottom, -far, far), within("top of an obstacle", b.Top, -far, far))
	if !(b.Bottom < b.Top) {
		errs = errors.Join(errs, errors.New("an obstacle ends below its bottom"))
	}
	return errs
}

// Validate reports every value that is missing or impossible.
func (n Near) Validate() error {
	if len(n.Obstacles) == 0 {
		return nil
	}
	l := n.Layout
	errs := []error{within("modules beside each other", float64(l.Across), 1, 10000), within("modules above each other", float64(l.Up), 1, 10000),
		within("width of a module", l.Width, 0.05, 10), within("height of a module", l.Height, 0.05, 10), within("cell groups of a module", float64(l.Groups), 1, 100)}
	for i, obstacle := range n.Obstacles {
		if obstacle == nil {
			errs = append(errs, fmt.Errorf("obstacle %d is missing", i))
		} else {
			errs = append(errs, obstacle.Validate())
		}
	}
	return errors.Join(errs...)
}

// lit is the share of the direct light that the darkest cell of each group gets, in the
// order of the strings, and the mean share of all cells. It is empty when nothing is in
// the shade.
func (n Near) lit(sun SunPosition, panel Panel) (darkest []float64, mean float64) {
	if len(n.Obstacles) == 0 || sun.ApparentZenith >= 90 || panel.Facing(sun) <= 0 {
		return nil, 1
	}
	l, to := n.Layout, sun.toward()
	right, up, _ := panel.axes()
	wide, high, stepsAcross, stepsUp := l.Width, l.Height, 1, 1 // of a group
	if l.Width > l.Height {
		high, stepsUp = l.Height/float64(l.Groups), l.Groups
	} else {
		wide, stepsAcross = l.Width/float64(l.Groups), l.Groups
	}
	const cell = 0.17 // m, about the size of a cell
	cellsAcross, cellsUp := max(1, int(math.Round(wide/cell))), max(1, int(math.Round(high/cell)))

	darkest = make([]float64, 0, l.Across*l.Up*l.Groups)
	sum := 0.0
	for row := range l.Up {
		for column := range l.Across {
			for group := range l.Groups {
				left := (float64(column)-float64(l.Across)/2)*l.Width + float64(group%stepsAcross)*wide
				low := (float64(row)-float64(l.Up)/2)*l.Height + float64(group%stepsUp)*high
				share := 1.0
				for i := range cellsAcross * cellsUp {
					x := left + (float64(i%cellsAcross)+0.5)*wide/float64(cellsAcross)
					y := low + (float64(i/cellsAcross)+0.5)*high/float64(cellsUp)
					point, through := vector{}.plus(right, x).plus(up, y), 1.0
					for _, obstacle := range n.Obstacles {
						through *= 1 - obstacle.Hides(point, to)
					}
					share = math.Min(share, through)
					sum += through
				}
				darkest = append(darkest, share)
			}
		}
	}
	all := float64(len(darkest) * cellsAcross * cellsUp)
	if sum == all {
		return nil, 1
	}
	return darkest, sum / all
}
