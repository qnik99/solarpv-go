package solarpv

import (
	"math"
	"slices"
)

// bypass is the voltage that a bypass diode takes while it carries the current, in V.
const bypass = 0.5

// level is a number of cell groups of a string that get the same light.
type level struct {
	light  float64 // W/m² on the cells
	count  float64
	diode  Diode   // of a whole module
	limit  float64 // current above which the bypass diodes take over, A
	groups float64 // in a module
}

// at is the voltage of one group at a current of the string, and how fast it changes
// with the current.
func (l level) at(current float64) (voltage, slope float64) {
	if current >= l.limit {
		return -bypass, 0
	}
	d := l.diode
	// More current than the light makes flows through the shunt.
	inside := solve(d.Thermal*math.Log1p(math.Max(d.Light-current, 0)/d.Saturation), func(x float64) float64 {
		now, change, _ := d.at(x)
		return (now - current) / change
	})
	_, change, _ := d.at(inside)
	voltage, slope = inside-current*d.Series, 1/change-d.Series
	if voltage /= l.groups; voltage < -bypass {
		return -bypass, 0
	}
	return voltage, slope / l.groups
}

// mixed is a string whose cell groups get different light.
type mixed struct {
	levels []level
	cable  float64 // Ω
	alike  float64 // number of equal strings
	most   float64 // current at which all bypass diodes carry it, A
	open   float64 // open circuit voltage
	last   float64 // current that was found last, where the next search starts
}

func (m *mixed) at(current float64) (voltage, slope float64) {
	voltage, slope = -current*m.cable, -m.cable
	for _, l := range m.levels {
		v, change := l.at(current)
		voltage += l.count * v
		slope += l.count * change
	}
	return voltage, slope
}

// current is the current of the string at a voltage, and how fast it changes with the
// voltage. No current flows back.
func (m *mixed) current(voltage float64) (current, slope float64) {
	if voltage >= m.open {
		return 0, 0
	}
	// Newton's steps. One that leaves the range that is still possible is replaced by
	// its middle.
	low, high := 0.0, m.most
	for range 200 {
		if !(m.last > low && m.last < high) {
			m.last = (low + high) / 2
		}
		current = m.last
		now, change := m.at(current)
		slope = 1 / change
		if now > voltage {
			low = current
		} else {
			high = current
		}
		if math.Abs(now-voltage) < 1e-10*m.open || high-low < 1e-13*m.most {
			break
		}
		m.last = current - (now-voltage)*slope
	}
	return current, slope
}

// operateMixed is [Strings.Operate] for modules whose cell groups get different light, in
// W/m², in the order of the strings. The inverter finds the best of the maxima.
func (s Strings) operateMixed(light []float64, groups int, cellTemperature float64) Point {
	var all []mixed
	size := s.Series * groups
	for i := range s.Parallel {
		part := slices.Clone(light[i*size : (i+1)*size])
		slices.Sort(part)
		m := mixed{alike: 1, cable: s.Cable}
		for _, value := range part {
			if n := len(m.levels); n > 0 && m.levels[n-1].light == value {
				m.levels[n-1].count++
			} else {
				m.levels = append(m.levels, level{light: value, count: 1, groups: float64(groups)})
			}
		}
		same := func(other mixed) bool {
			return slices.EqualFunc(other.levels, m.levels, func(a, b level) bool { return a.light == b.light && a.count == b.count })
		}
		if known := slices.IndexFunc(all, same); known >= 0 {
			all[known].alike++
			continue
		}
		for j := range m.levels {
			l := &m.levels[j]
			if l.light > 0 {
				l.diode = s.Module.At(l.light, cellTemperature)
				l.limit = l.diode.CurrentAt(-bypass * l.groups)
				m.most = math.Max(m.most, l.limit)
			}
		}
		m.open, _ = m.at(0)
		all = append(all, m)
	}
	flow := func(voltage float64) (current, slope float64) {
		for i := range all {
			one, change := all[i].current(voltage)
			current += all[i].alike * one
			slope += all[i].alike * change
		}
		return current, slope
	}

	// Between two voltages at which the bypass diodes of some groups take over, or a
	// string stops, the power has one maximum.
	low, high := s.Input.TrackLow, 0.0
	var ends []float64
	for i := range all {
		high = math.Max(high, all[i].open)
		ends = append(ends, all[i].open)
		for _, l := range all[i].levels {
			end, _ := all[i].at(l.limit)
			ends = append(ends, end)
		}
	}
	if low >= high {
		return Point{}
	}
	tiny := 1e-7 * high // away from the ends, where the slope jumps
	if s.Input.TrackHigh > 0 {
		high = math.Min(high, s.Input.TrackHigh)
	}
	ends = append(ends, low, high)
	slices.Sort(ends)
	best := Point{}
	// rise is how fast the power grows with the voltage.
	rise := func(voltage float64) float64 {
		current, slope := flow(voltage)
		if point := (Point{voltage, current}); point.Power() > best.Power() {
			best = point
		}
		return current + voltage*slope
	}
	rise(low)
	rise(high)
	for i := len(ends) - 1; i > 0; i-- {
		from, to := math.Max(ends[i-1], low)+tiny, math.Min(ends[i], high)-tiny
		if from >= to {
			continue
		}
		first := rise(from)
		if current, _ := flow(from); first <= 0 || to*current <= best.Power() { // no more than this is possible here
			continue
		}
		if last := rise(to); last < 0 {
			root(from, to, first, last, 1e-8*high, rise)
		}
	}
	if limit := s.Input.MaxCurrent; limit > 0 && best.Current > limit {
		// Less current flows at a higher voltage.
		from, to := best.Voltage, 0.0
		for _, m := range all {
			to = math.Max(to, m.open)
		}
		voltage := root(from, to, best.Current-limit, -limit, 1e-9*to, func(voltage float64) float64 {
			current, _ := flow(voltage)
			return current - limit
		})
		current, _ := flow(voltage)
		best = Point{voltage, current}
	}
	return best
}

// root finds where a function between two points is 0, to a tolerance. Its values at
// both ends have different signs. It bends the function straight around the middle
// (Ridders, 1979), so the range is at most half as wide after each step.
func root(from, to, low, high, tolerance float64, at func(float64) float64) float64 {
	found := math.Inf(1)
	for range 100 {
		middle := (from + to) / 2
		half := at(middle)
		before := found
		found = middle + (middle-from)*math.Copysign(half, half*(low-high))/math.Sqrt(half*half-low*high)
		value := at(found)
		if value == 0 || half == 0 || math.Abs(found-before) < tolerance || to-from < tolerance {
			break
		}
		// The new range lies between the two of the four points with different signs.
		for _, point := range [2][2]float64{{middle, half}, {found, value}} {
			if point[0] <= from || point[0] >= to {
				continue
			}
			if (point[1] < 0) == (low < 0) {
				from, low = point[0], point[1]
			} else {
				to, high = point[0], point[1]
			}
		}
	}
	return found
}
