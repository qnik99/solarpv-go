package solarpv

import (
	"errors"
	"fmt"
	"math"
)

const (
	boltzmann   = 1.380649e-23 / 1.602176634e-19 // eV/K
	freezing    = 273.15                         // K
	roomKelvin  = 25 + freezing                  // the reference temperature of data sheets
	siliconGap  = 1.121                          // eV at 25 °C
	siliconWarm = -0.0002677                     // change of the gap for each K, as a share
)

// ModuleModel gives the circuit of a module for the irradiance on its cells in
// W/m², after the cover, and the temperature of its cells in °C.
type ModuleModel interface {
	At(irradiance, cellTemperature float64) Diode
	Validate() error
}

// CECModule is a module by the model of De Soto et al. (2006) with the correction
// of the California Energy Commission (CEC). The values are for 1000 W/m² and
// 25 °C. [FitDatasheet] and [ReadCECModules] give them.
type CECModule struct {
	Light       float64 // A
	Saturation  float64 // A
	Series      float64 // Ω
	Shunt       float64 // Ω
	Thermal     float64 // V
	LightChange float64 // change of the short circuit current, A for each °C
	Adjust      float64 // correction of LightChange in percent, 0 for De Soto alone
}

// At implements [ModuleModel].
func (m CECModule) At(irradiance, cellTemperature float64) Diode {
	kelvin := cellTemperature + freezing
	warmer := kelvin - roomKelvin
	ratio := kelvin / roomKelvin
	gap := siliconGap * (1 + siliconWarm*warmer)
	return Diode{
		Light: irradiance / 1000 * (m.Light + m.LightChange*(1-m.Adjust/100)*warmer),
		Saturation: m.Saturation * ratio * ratio * ratio *
			math.Exp((siliconGap/roomKelvin-gap/kelvin)/boltzmann),
		Series:  m.Series,
		Shunt:   m.Shunt * 1000 / irradiance,
		Thermal: m.Thermal * ratio,
	}
}

// Validate implements [ModuleModel].
func (m CECModule) Validate() error {
	return errors.Join(
		above("light current", m.Light), above("saturation current", m.Saturation),
		notBelow("series resistance", m.Series), above("shunt resistance", m.Shunt),
		above("thermal voltage", m.Thermal),
		within("change of the current in A for each °C", m.LightChange, -0.1, 0.1),
		within("adjustment in percent", m.Adjust, -200, 200))
}

// PVsystModule is a module by the model of PVsyst. [ReadPAN] makes one from a PAN file.
// The values are for 1000 W/m² and 25 °C. The loss by recombination of some thin film
// modules is not included.
type PVsystModule struct {
	Light          float64 // A
	Saturation     float64 // A
	Series         float64 // Ω
	Shunt          float64 // Ω
	ShuntDark      float64 // Ω without light
	ShuntExponent  float64 // usually 5.5
	Ideality       float64
	IdealityChange float64 // for each °C
	Cells          int     // in series
	LightChange    float64 // A for each °C
	Gap            float64 // eV, 1.121 for silicon
}

// At implements [ModuleModel].
func (m PVsystModule) At(irradiance, cellTemperature float64) Diode {
	kelvin := cellTemperature + freezing
	warmer := kelvin - roomKelvin
	ratio := kelvin / roomKelvin
	ideality := m.Ideality + m.IdealityChange*warmer
	fade := math.Exp(-m.ShuntExponent)
	shunt := math.Max(0, (m.Shunt-m.ShuntDark*fade)/(1-fade))
	return Diode{
		Light: irradiance / 1000 * (m.Light + m.LightChange*warmer),
		Saturation: m.Saturation * ratio * ratio * ratio *
			math.Exp(m.Gap/(boltzmann*ideality)*(1/roomKelvin-1/kelvin)),
		Series:  m.Series,
		Shunt:   shunt + (m.ShuntDark-shunt)*math.Exp(-m.ShuntExponent*irradiance/1000),
		Thermal: ideality * boltzmann * float64(m.Cells) * kelvin,
	}
}

// Validate implements [ModuleModel].
func (m PVsystModule) Validate() error {
	return errors.Join(
		above("light current", m.Light), above("saturation current", m.Saturation),
		notBelow("series resistance", m.Series), above("shunt resistance", m.Shunt),
		above("shunt resistance without light", m.ShuntDark), above("shunt exponent", m.ShuntExponent),
		within("ideality", m.Ideality, 0.5, 3), within("change of the ideality for each °C", m.IdealityChange, -0.01, 0.01),
		above("number of cells", float64(m.Cells)),
		within("change of the current in A for each °C", m.LightChange, -0.1, 0.1),
		within("gap in eV", m.Gap, 0.5, 3))
}

// Checks of a value. They also refuse a value that is not a number.

func within(name string, value, low, high float64) error {
	if value >= low && value <= high {
		return nil
	}
	return fmt.Errorf("%s is %g, not between %g and %g", name, value, low, high)
}

func above(name string, value float64) error {
	if value > 0 && !math.IsInf(value, 0) {
		return nil
	}
	return fmt.Errorf("%s is %g, not above 0", name, value)
}

func notBelow(name string, value float64) error {
	if value >= 0 && !math.IsInf(value, 0) {
		return nil
	}
	return fmt.Errorf("%s is %g, below 0", name, value)
}
