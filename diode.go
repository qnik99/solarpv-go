package solarpv

import "math"

// Diode is a module at one irradiance and one cell temperature, as an electrical
// circuit with a single diode. A [ModuleModel] gives one.
type Diode struct {
	Light      float64 // current that the light makes, A
	Saturation float64 // saturation current of the diode, A
	Series     float64 // series resistance, Ω
	Shunt      float64 // shunt resistance, Ω, or infinite
	Thermal    float64 // ideality × cells in series × thermal voltage, V
}

// Point is one point of a current-voltage curve.
type Point struct {
	Voltage float64 // V
	Current float64 // A
}

// Power is the power at the point, in W.
func (p Point) Power() float64 { return p.Voltage * p.Current }

// All points come from the voltage x over the diode itself. The current falls with
// x along a curve that bends down, so the steps of Newton from the right side
// come closer to the answer every time and never pass it.

// at gives the current and its first two derivatives for a diode voltage.
func (d Diode) at(x float64) (current, slope, bend float64) {
	grow := d.Saturation * math.Exp(x/d.Thermal)
	return d.Light - (grow - d.Saturation) - x/d.Shunt,
		-grow/d.Thermal - 1/d.Shunt,
		-grow / (d.Thermal * d.Thermal)
}

// solve follows Newton's steps down from start until they no longer matter.
func solve(start float64, step func(x float64) float64) float64 {
	x := start
	for range 200 {
		next := x - step(x)
		if !(math.Abs(next-x) > 1e-15*math.Abs(x)) {
			return next
		}
		x = next
	}
	return x
}

// open is the diode voltage without current, which is also the voltage outside.
func (d Diode) open() float64 {
	return solve(d.Thermal*math.Log1p(d.Light/d.Saturation), func(x float64) float64 {
		current, slope, _ := d.at(x)
		return current / slope
	})
}

// inside is the diode voltage for a voltage of the module.
func (d Diode) inside(voltage float64) float64 {
	return solve(math.Max(d.open(), voltage), func(x float64) float64 {
		current, slope, _ := d.at(x)
		return (x - d.Series*current - voltage) / (1 - d.Series*slope)
	})
}

// OpenCircuit is the voltage without a load, in V.
func (d Diode) OpenCircuit() float64 {
	if !(d.Light > 0) {
		return 0
	}
	return d.open()
}

// ShortCircuit is the current with the ends joined, in A.
func (d Diode) ShortCircuit() float64 { return d.CurrentAt(0) }

// CurrentAt is the current at a voltage, in A. It is negative above the open
// circuit voltage. In the dark the result is always 0.
func (d Diode) CurrentAt(voltage float64) float64 {
	if !(d.Light > 0) {
		return 0
	}
	current, _, _ := d.at(d.inside(voltage))
	return current
}

// VoltageAt is the voltage at a current from 0 to the short circuit current, in V.
// It is not a number for more current than the light makes.
func (d Diode) VoltageAt(current float64) float64 {
	if !(d.Light > 0) {
		return 0
	}
	if current >= d.Light {
		return math.NaN()
	}
	return solve(d.Thermal*math.Log1p((d.Light-current)/d.Saturation), func(x float64) float64 {
		now, slope, _ := d.at(x)
		return (now - current) / slope
	}) - current*d.Series
}

// MaxPower is the point with the most power.
func (d Diode) MaxPower() Point {
	if !(d.Light > 0) {
		return Point{}
	}
	// The power has one maximum between the two ends of the curve. Steps that
	// leave the range that is still possible are replaced by its middle.
	high := d.open()
	low := d.inside(0)
	x := high - d.Thermal*math.Log1p(high/d.Thermal)
	for range 200 {
		if !(x > low && x < high) {
			x = (low + high) / 2
		}
		current, slope, bend := d.at(x)
		voltage, rise := x-d.Series*current, 1-d.Series*slope
		change := slope*voltage + current*rise
		if change > 0 {
			low = x
		} else {
			high = x
		}
		next := x - change/(bend*voltage+2*slope*rise-current*d.Series*bend)
		if !(math.Abs(next-x) > 1e-15*x) || high-low <= 1e-15*high {
			break
		}
		x = next
	}
	current, _, _ := d.at(x)
	return Point{Voltage: x - d.Series*current, Current: current}
}
