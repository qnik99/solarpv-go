package solarpv

import "math"

// Module is the DC side of an array by the model of PVWatts.
type Module struct {
	Power       float64 // W at 1000 W/m² and a cell temperature of 25 °C
	Temperature float64 // change of the power for each °C as a share, for example -0.0035
	// LowLight corrects the power at low light by Marion (2008), 0 for none. It is
	// the share of the rated power that is missing at 200 W/m².
	LowLight float64
}

// DC is the DC power in W. Irradiance is what reaches the cells, after the cover.
func (m Module) DC(irradiance, cellTemperature float64) float64 {
	power := irradiance * 0.001 * m.Power * (1 + m.Temperature*(cellTemperature-25))
	if m.LowLight == 0 {
		return power
	}
	missing := m.LowLight * (1000 - irradiance) / 800
	if irradiance <= 200 {
		missing = m.LowLight * (1 - math.Pow(1-irradiance/200, 4))
	}
	return math.Max(power-m.Power*missing, 0)
}

// Losses are the losses of a system in percent, as in PVWatts version 5.
type Losses struct {
	Soiling, Shading, Snow, Mismatch, Wiring, Connections float64
	LightInduced, Nameplate, Age, Availability            float64
}

// PVWattsLosses are the usual losses of PVWatts. Together they are 14.08%.
func PVWattsLosses() Losses {
	return Losses{Soiling: 2, Shading: 3, Mismatch: 2, Wiring: 2, Connections: 0.5,
		LightInduced: 1.5, Nameplate: 1, Availability: 3}
}

func (l Losses) all() [10]float64 {
	return [...]float64{l.Soiling, l.Shading, l.Snow, l.Mismatch, l.Wiring, l.Connections,
		l.LightInduced, l.Nameplate, l.Age, l.Availability}
}

// Total is all losses together in percent. Each one takes its share of what the
// others leave.
func (l Losses) Total() float64 {
	left := 1.0
	for _, loss := range l.all() {
		left *= 1 - loss/100
	}
	return (1 - left) * 100
}

// Inverter is an inverter by the model of PVWatts version 5.
type Inverter struct {
	DCLimit   float64 // W of DC at which it reaches its full AC power
	Nominal   float64 // efficiency at full power
	Reference float64 // efficiency of the inverter that the curve comes from
}

// PVWattsInverter is an inverter with the usual efficiency of PVWatts, 96%.
func PVWattsInverter(dcLimit float64) Inverter {
	return Inverter{DCLimit: dcLimit, Nominal: 0.96, Reference: 0.9637}
}

// InverterForAC is an inverter with the usual efficiency and a full AC power in W.
func InverterForAC(power float64) Inverter { return PVWattsInverter(power / 0.96) }

// AC is the AC power in W. Above its limit the inverter cuts the power off, and at
// very low power it gives none.
func (i Inverter) AC(dc float64) float64 {
	if dc == 0 {
		return 0
	}
	load := dc / i.DCLimit
	efficiency := i.Nominal / i.Reference * (-0.0162*load - 0.0059/load + 0.9858)
	return math.Max(0, math.Min(i.Nominal*i.DCLimit, efficiency*dc))
}
