package solarpv

import (
	"errors"
	"math"
)

// SandiaModule is a module by the model of the Sandia laboratories, "SAPM" (King et
// al., 2004). Its values come from measurements outdoors. [ReadSandiaModules] reads
// them. They are for 1000 W/m² and 25 °C.
type SandiaModule struct {
	ShortCircuit                      float64 // A
	OpenCircuit                       float64 // V
	MaxPower                          Point
	ShortCircuitChange, CurrentChange float64 // for each °C as a share, the second at maximum power
	OpenCircuitChange, VoltageChange  float64 // V for each °C, the second at maximum power
	OpenCircuitDim, VoltageDim        float64 // how much those two change without light, V for each °C
	Cells                             int     // in series
	Ideality                          float64
	C0, C1, C2, C3                    float64
}

// SandiaPoints are the points of the curve that the model gives.
type SandiaPoints struct {
	ShortCircuit float64 // A
	OpenCircuit  float64 // V
	MaxPower     Point
}

// At is the module at an irradiance on the cells in W/m² and a cell temperature in °C.
func (m SandiaModule) At(irradiance, cellTemperature float64) SandiaPoints {
	suns := irradiance / 1000
	if !(suns > 0) {
		return SandiaPoints{}
	}
	warmer := cellTemperature - 25
	thermal := m.Ideality * boltzmann * (cellTemperature + freezing)
	dim, cells := thermal*math.Log(suns), float64(m.Cells)
	return SandiaPoints{
		ShortCircuit: m.ShortCircuit * suns * (1 + m.ShortCircuitChange*warmer),
		OpenCircuit:  math.Max(0, m.OpenCircuit+cells*dim+(m.OpenCircuitChange+m.OpenCircuitDim*(1-suns))*warmer),
		MaxPower: Point{
			Voltage: math.Max(0, m.MaxPower.Voltage+m.C2*cells*dim+m.C3*cells*dim*dim+(m.VoltageChange+m.VoltageDim*(1-suns))*warmer),
			Current: m.MaxPower.Current * (m.C0*suns + m.C1*suns*suns) * (1 + m.CurrentChange*warmer),
		},
	}
}

// Validate reports every value that is missing or impossible.
func (m SandiaModule) Validate() error {
	return errors.Join(above("short circuit current", m.ShortCircuit), above("open circuit voltage", m.OpenCircuit),
		above("voltage at maximum power", m.MaxPower.Voltage), above("current at maximum power", m.MaxPower.Current),
		within("change of the short circuit current as a share", m.ShortCircuitChange, -0.01, 0.01),
		within("change of the current as a share", m.CurrentChange, -0.01, 0.01),
		within("change of the open circuit voltage", m.OpenCircuitChange, -5, 0), within("change of the voltage", m.VoltageChange, -5, 0),
		within("change without light of the open circuit voltage", m.OpenCircuitDim, -5, 5), within("change without light of the voltage", m.VoltageDim, -5, 5),
		above("number of cells", float64(m.Cells)), within("ideality", m.Ideality, 0.1, 10),
		within("C0", m.C0, 0, 5), within("C1", m.C1, -5, 5), within("C2", m.C2, -100, 100), within("C3", m.C3, -1000, 1000))
}

// SandiaStrings are equal modules by the model of Sandia, in equal strings.
type SandiaStrings struct {
	Module   SandiaModule
	Series   int // modules in each string
	Parallel int // strings
}

// DC implements [Source].
func (s SandiaStrings) DC(irradiance, cellTemperature float64) DC {
	point := s.Module.At(irradiance, cellTemperature).MaxPower
	return DC{Power: point.Power() * float64(s.Series) * float64(s.Parallel), Voltage: point.Voltage * float64(s.Series)}
}

// Validate implements [Source].
func (s SandiaStrings) Validate() error {
	return errors.Join(s.Module.Validate(), above("modules in series", float64(s.Series)), above("strings in parallel", float64(s.Parallel)))
}

// SandiaInverter is an inverter by the model of the Sandia laboratories. Its
// efficiency changes with the power and with the DC voltage, so it needs a [Source]
// that knows the voltage. [ReadCECInverters] reads the values.
type SandiaInverter struct {
	ACLimit    float64 // W
	DCLimit    float64 // W of DC at which it reaches its full AC power
	Voltage    float64 // V of DC for which the values are
	Start      float64 // W of DC that it needs to start
	Night      float64 // W that it takes from the grid while it does not run
	C0         float64 // 1/W, bends the curve of the efficiency
	C1, C2, C3 float64 // 1/V, change the DC limit, the start and C0 with the voltage
}

// AC implements [Inverter]. Each array has its own tracker, and the losses of the
// inverter are shared out by the power of the arrays. While it does not run, the
// result is negative.
func (i SandiaInverter) AC(arrays []DC) float64 {
	total := 0.0
	for _, array := range arrays {
		total += array.Power
	}
	if !(total >= i.Start && total > 0) {
		return -math.Abs(i.Night)
	}
	ac := 0.0
	for _, array := range arrays {
		more := array.Voltage - i.Voltage
		limit, start, bend := i.DCLimit*(1+i.C1*more), i.Start*(1+i.C2*more), i.C0*(1+i.C3*more)
		ac += array.Power / total * ((i.ACLimit/(limit-start)-bend*(limit-start))*(total-start) + bend*square(total-start))
	}
	return math.Min(i.ACLimit, ac)
}

// Validate implements [Inverter].
func (i SandiaInverter) Validate() error {
	return errors.Join(above("AC limit of the inverter", i.ACLimit), above("DC limit of the inverter", i.DCLimit),
		above("voltage of the inverter", i.Voltage), notBelow("start of the inverter", i.Start), notBelow("night power of the inverter", i.Night),
		within("C0", i.C0, -1, 1), within("C1", i.C1, -1, 1), within("C2", i.C2, -10, 10), within("C3", i.C3, -10, 10))
}

func (SandiaInverter) needsVoltage() bool { return true }
