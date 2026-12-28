package solarpv

import "math"

// Heating says how warm the cells get.
type Heating interface {
	// CellTemperature takes the total irradiance on the panel in W/m², the
	// temperature of the air in °C and the wind in m/s.
	CellTemperature(irradiance, air, wind float64) float64
}

// SandiaHeating is the model of King et al. (2004), "SAPM". It takes the wind at a
// height of 10 m.
type SandiaHeating struct {
	A, B float64
	Step float64 // difference between cell and back of the panel at 1000 W/m², °C
}

// OpenRackGlassGlass is a glass-glass panel on an open rack.
func OpenRackGlassGlass() SandiaHeating { return SandiaHeating{-3.47, -0.0594, 3} }

// CloseRoofGlassGlass is a glass-glass panel close to a roof.
func CloseRoofGlassGlass() SandiaHeating { return SandiaHeating{-2.98, -0.0471, 1} }

// OpenRackGlassPolymer is a glass-polymer panel on an open rack.
func OpenRackGlassPolymer() SandiaHeating { return SandiaHeating{-3.56, -0.0750, 3} }

// InsulatedGlassPolymer is a glass-polymer panel with an insulated back.
func InsulatedGlassPolymer() SandiaHeating { return SandiaHeating{-2.81, -0.0455, 0} }

// CellTemperature implements [Heating].
func (h SandiaHeating) CellTemperature(irradiance, air, wind float64) float64 {
	return irradiance*math.Exp(h.A+h.B*wind) + air + irradiance/1000*h.Step
}

// FaimanHeating is the model of Faiman (2008), as in IEC 61853.
type FaimanHeating struct {
	Constant float64 // W/(m²·K), usually 25
	Wind     float64 // W/(m²·K) for each m/s, usually 6.84
}

// CellTemperature implements [Heating].
func (h FaimanHeating) CellTemperature(irradiance, air, wind float64) float64 {
	return air + irradiance/(h.Constant+h.Wind*wind)
}

// PVsystHeating is the model that PVsyst uses.
type PVsystHeating struct {
	Constant   float64 // W/(m²·K): 29 free standing, 20 semi-integrated, 15 insulated
	Wind       float64 // W/(m²·K) for each m/s, usually 0
	Efficiency float64 // of the module, usually 0.1
	Absorption float64 // share of the light that is absorbed, usually 0.9
}

// CellTemperature implements [Heating].
func (h PVsystHeating) CellTemperature(irradiance, air, wind float64) float64 {
	return air + irradiance*h.Absorption*(1-h.Efficiency)/(h.Constant+h.Wind*wind)
}

// NominalHeating is the model of Ross (1980). It takes the nominal operating cell
// temperature (NOCT) of a data sheet in °C and does not use the wind.
type NominalHeating float64

// CellTemperature implements [Heating].
func (noct NominalHeating) CellTemperature(irradiance, air, _ float64) float64 {
	return air + (float64(noct)-20)/800*irradiance
}
