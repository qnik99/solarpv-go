package solarpv

import (
	"errors"
	"fmt"
	"math"
)

// Datasheet holds the values of a module at 1000 W/m² and 25 °C, as its maker
// gives them.
type Datasheet struct {
	MaxPower     Point
	OpenCircuit  float64 // V
	ShortCircuit float64 // A
	// Changes for each °C as a share. A data sheet gives percent: 0.05%/°C is
	// 0.0005 here and -0.27%/°C is -0.0027.
	CurrentChange float64 // of the short circuit current
	VoltageChange float64 // of the open circuit voltage
}

// Validate reports every value that is missing or impossible.
func (s Datasheet) Validate() error {
	return errors.Join(
		above("open circuit voltage", s.OpenCircuit), above("short circuit current", s.ShortCircuit),
		within("share of the voltage at maximum power", s.MaxPower.Voltage/s.OpenCircuit, 0.5, 0.99),
		within("share of the current at maximum power", s.MaxPower.Current/s.ShortCircuit, 0.5, 0.999),
		within("change of the current for each °C as a share", s.CurrentChange, -0.005, 0.005),
		within("change of the voltage for each °C as a share", s.VoltageChange, -0.01, -0.0001))
}

// FitDatasheet finds the module by De Soto that gives the values of a data sheet:
// the three points of the curve, the maximum at the stated point, and the change
// of the voltage with the temperature. It returns an error when no module with
// real resistances does, which mostly means a wrong number in the data sheet.
func FitDatasheet(s Datasheet) (CECModule, error) {
	if err := s.Validate(); err != nil {
		return CECModule{}, fmt.Errorf("data sheet: %w", err)
	}
	// Only where the search starts depends on the number of cells, so a guess from
	// the usual 0.65 V of a cell is enough.
	usual := boltzmann * roomKelvin * s.OpenCircuit / 0.65
	mostSeries := (s.OpenCircuit - s.MaxPower.Voltage) / s.MaxPower.Current
	for _, ideality := range [...]float64{1, 1.2, 0.9, 1.4, 0.8, 1.6, 1.8, 2, 0.7} {
		for _, share := range [...]float64{0.5, 0.25, 0.75, 0.05} {
			if m, ok := s.fit(ideality*usual, share*mostSeries); ok {
				return m, nil
			}
		}
	}
	return CECModule{}, errors.New("data sheet: no single diode module gives these values")
}

// fit looks for the thermal voltage and the series resistance with damped steps of
// Newton. The other three values follow from them directly.
func (s Datasheet) fit(thermal, series float64) (CECModule, bool) {
	miss := func(a, r float64) (m CECModule, first, second float64) {
		m = s.circuit(a, r)
		first, second = s.misses(m)
		return m, first, second
	}
	m, f, g := miss(thermal, series)
	for range 60 {
		size := math.Hypot(f, g)
		if size < 1e-12 {
			break
		}
		da, dr := thermal*1e-6, s.OpenCircuit/s.ShortCircuit*1e-7
		_, fa, ga := miss(thermal+da, series)
		_, fr, gr := miss(thermal, series+dr)
		fa, ga, fr, gr = (fa-f)/da, (ga-g)/da, (fr-f)/dr, (gr-g)/dr
		determinant := fa*gr - fr*ga
		stepA, stepR := (f*gr-g*fr)/determinant, (g*fa-f*ga)/determinant
		better := false
		for damp := 1.0; damp > 1e-6; damp /= 2 {
			a, r := thermal-damp*stepA, series-damp*stepR
			if !(a > 0) {
				continue
			}
			if tried, nf, ng := miss(a, r); math.Hypot(nf, ng) < size {
				thermal, series, m, f, g, better = a, r, tried, nf, ng, true
				break
			}
		}
		if !better {
			break
		}
	}
	return m, math.Hypot(f, g) < 1e-9 && m.Validate() == nil
}

// circuit is the module whose curve passes the three points of the data sheet, for
// a thermal voltage and a series resistance.
func (s Datasheet) circuit(thermal, series float64) CECModule {
	// The current of the diode at open circuit is one unknown, because the
	// saturation current alone is a very small number.
	grow := func(x float64) float64 {
		return math.Exp((x-s.OpenCircuit)/thermal) - math.Exp(-s.OpenCircuit/thermal)
	}
	short := s.ShortCircuit * series
	peak := s.MaxPower.Voltage + s.MaxPower.Current*series
	a1, b1 := grow(s.OpenCircuit)-grow(short), s.OpenCircuit-short
	a2, b2 := grow(s.OpenCircuit)-grow(peak), s.OpenCircuit-peak
	determinant := a1*b2 - a2*b1
	diode := (s.ShortCircuit*b2 - s.MaxPower.Current*b1) / determinant
	leak := (a1*s.MaxPower.Current - a2*s.ShortCircuit) / determinant
	return CECModule{
		Light:       diode*grow(s.OpenCircuit) + leak*s.OpenCircuit,
		Saturation:  diode * math.Exp(-s.OpenCircuit/thermal),
		Series:      series,
		Shunt:       1 / leak,
		Thermal:     thermal,
		LightChange: s.CurrentChange * s.ShortCircuit,
	}
}

// misses says how far the maximum is from the stated point, and how far the open
// circuit at a slightly higher temperature is from the stated change.
func (s Datasheet) misses(m CECModule) (peak, warm float64) {
	x := s.MaxPower.Voltage + s.MaxPower.Current*m.Series
	_, slope, _ := m.At(1000, 25).at(x)
	peak = 1 + s.MaxPower.Voltage/s.MaxPower.Current*slope/(1-m.Series*slope)
	const warmer = 2
	current, _, _ := m.At(1000, 25+warmer).at(s.OpenCircuit * (1 + s.VoltageChange*warmer))
	return peak, current / s.ShortCircuit
}
