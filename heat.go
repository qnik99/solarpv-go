package solarpv

import (
	"errors"
	"math"
	"time"
)

const stefanBoltzmann = 5.670374419184431e-08 // W/(m²·K⁴)

// SkyHeating is the model of Faiman (2008) with the heat that the panel radiates to a
// cold sky, by Driesse et al. (2022). It needs the infrared light of the sky in
// [Weather], and is [FaimanHeating] without it.
type SkyHeating struct {
	FaimanHeating
	Emissivity float64 // of the panel, usually 0.88
	SkyView    float64 // share of the sky that the panel sees, usually 1
}

// CellTemperatureUnder is [Heating.CellTemperature] under a sky that sends down
// infrared light, in W/m² on a horizontal surface.
func (h SkyHeating) CellTemperatureUnder(irradiance, air, wind, infrared float64) float64 {
	up := stefanBoltzmann * math.Pow(air+freezing, 4)
	return h.CellTemperature(irradiance-h.Emissivity*h.SkyView*(up-infrared), air, wind)
}

// Validate reports every value that is missing or impossible.
func (h SkyHeating) Validate() error {
	return errors.Join(above("constant of the heating", h.Constant), notBelow("wind factor of the heating", h.Wind),
		within("emissivity", h.Emissivity, 0, 1), within("view of the sky", h.SkyView, 0, 1))
}

// RoofHeating is the model of the System Advisor Model (SAM) for the nominal operating
// cell temperature (NOCT), with the wind, the height and the gap to the roof.
type RoofHeating struct {
	Nominal    float64 // NOCT of the data sheet, °C
	Efficiency float64 // of the module, for example 0.2
	Absorption float64 // share of the light that is absorbed, usually 0.9
	Storeys    int     // 1 for one storey or a rack on the ground, or 2
	Gap        float64 // m between panels and roof, 0 without a roof behind them
}

// CellTemperature implements [Heating].
func (h RoofHeating) CellTemperature(irradiance, air, wind float64) float64 {
	warmer := 0.0
	// The model has steps at whole and half inches, which are not exact in metres.
	switch inches := math.Round(h.Gap/0.0254*1e6) / 1e6; {
	case inches <= 0 || inches > 3.5:
	case inches < 0.5:
		warmer = 18
	case inches < 1.5:
		warmer = 11
	case inches < 2.5:
		warmer = 6
	default:
		warmer = 2
	}
	near := 0.51 * wind
	if h.Storeys == 2 {
		near = 0.61 * wind
	}
	return air + irradiance/800*(h.Nominal+warmer-20)*(1-h.Efficiency/h.Absorption)*9.5/(5.7+3.8*near)
}

// Validate reports every value that is missing or impossible.
func (h RoofHeating) Validate() error {
	return errors.Join(within("nominal temperature", h.Nominal, 20, 100), within("efficiency of the module", h.Efficiency, 0, 0.6),
		within("absorption", h.Absorption, 0.5, 1), within("storeys", float64(h.Storeys), 1, 2), within("gap", h.Gap, 0, 100))
}

// WindAt turns the wind at one height into the wind at another, by the power law. The
// exponent is about 0.14 over open land and 0.34 where people live.
func WindAt(wind, measuredHeight, height, exponent float64) float64 {
	return wind * math.Pow(height/measuredHeight, exponent)
}

// SmoothTemperature is the temperature of cells that need time to warm up and cool
// down, by Prilliman et al. (2020). It takes the temperatures of any [Heating] and the
// wind in m/s, in even steps shorter than 20 minutes. Longer steps change nothing. Mass
// is the one of the module in kg/m², about 11.
func SmoothTemperature(cells, wind []float64, step time.Duration, mass float64) []float64 {
	out := append([]float64(nil), cells...)
	if step <= 0 || step >= 20*time.Minute {
		return out
	}
	window := int(20 * time.Minute / step)
	for i := 1; i < len(cells); i++ {
		slow := 0.0046 + 0.00046*wind[i] - 0.00023*mass - 1.6e-5*wind[i]*mass
		sum, weights := 0.0, 0.0
		for back := 1; back <= min(window, i); back++ {
			weight := math.Exp(-slow * float64(back) * step.Seconds())
			sum += weight * cells[i-back]
			weights += weight
		}
		out[i] = sum / weights
	}
	return out
}

// HeatMoment is one step of a series for [SlowHeating]. The steps are in order.
type HeatMoment struct {
	Time       time.Time
	Irradiance float64 // total on the panel, W/m²
	Air        float64 // °C
	Wind       float64 // m/s
}

// SlowHeating is the model of Fuentes (1987) for a panel that stores heat, as in the
// first versions of PVWatts.
type SlowHeating struct {
	Installed  float64 // nominal temperature (NOCT) where the panel stands, °C: 45 on a rack, 49 on a roof
	Height     float64 // of the panel, m
	WindHeight float64 // of the wind measurement, m
	Tilt       float64 // degrees
	Width      float64 // of the module, m
	Length     float64 // of the module, m
	Emissivity float64
	Absorption float64
}

// UsualSlowHeating has the usual values.
func UsualSlowHeating(installed, tilt float64) SlowHeating {
	return SlowHeating{Installed: installed, Height: 5, WindHeight: 9.144, Tilt: tilt, Width: 0.31579, Length: 1.2, Emissivity: 0.84, Absorption: 0.83}
}

// CellTemperatures is the temperature at the end of each step in °C.
func (h SlowHeating) CellTemperatures(moments []HeatMoment) []float64 {
	const room, coldSky, boltzmann = 293.15, 282.21, 5.669e-8 // as in the model
	fourth := func(x float64) float64 { return x * x * x * x }
	size := 2 * h.Width * h.Length / (h.Width + h.Length)
	glow := h.Emissivity * boltzmann

	// First the nominal conditions, which tell how much more the back loses.
	nominal := h.Installed + freezing
	warmer := nominal - room
	moved := h.convection((nominal+room)/2, 1, warmer, size, false)
	radiated := glow * (nominal*nominal + room*room) * (nominal + room)
	back := (h.Absorption*800 - glow*(fourth(nominal)-fourth(coldSky)) - moved*warmer) / ((radiated + moved) * warmer)
	ground := math.Pow(fourth(nominal)-back*(fourth(nominal)-fourth(room)), 0.25)
	ground = math.Min(math.Max(ground, room), nominal)
	groundShare := (ground - room) / warmer
	both := (h.Absorption*800 - glow*(2*fourth(nominal)-fourth(coldSky)-fourth(ground))) / (moved * warmer)
	stored := 11000.0 // J/(m²·K)
	if nominal > 321.15 {
		stored *= 1 + (nominal-321.15)/12
	}

	out := make([]float64, len(moments))
	last, lastSun := room, 0.0
	for i, m := range moments {
		seconds := 3600 * stepHours(len(moments), i, func(i int) time.Time { return moments[i].Time })
		air, sun := m.Air+freezing, m.Irradiance*h.Absorption
		sky := 0.68*0.0552*math.Pow(air, 1.5) + 0.32*air
		wind := m.Wind*math.Pow(h.Height/h.WindHeight, 0.2) + 1e-4
		panel := last
		for range 10 {
			toAir := both * h.convection((panel+air)/2, wind, math.Abs(panel-air), size, true)
			toSky := glow * (panel*panel + sky*sky) * (panel + sky)
			ground := air + groundShare*(panel-air)
			toGround := glow * (panel*panel + ground*ground) * (panel + ground)
			all := toAir + toSky + toGround
			speed := -all / stored * seconds
			left := 0.0
			if speed > -10 {
				left = math.Exp(speed)
			}
			panel = last*left + ((1-left)*(toAir*air+toSky*sky+toGround*ground+lastSun+(sun-lastSun)/speed)+sun-lastSun)/all
		}
		out[i] = panel - freezing
		last, lastSun = panel, sun
	}
	return out
}

// convection is the heat that the air takes from one side, in W/(m²·K).
func (h SlowHeating) convection(kelvin, wind, warmer, size float64, turbulent bool) float64 {
	density := 0.003484 * StandardPressure / kelvin
	viscosity := 0.24237e-6 * math.Pow(kelvin, 0.76) / density
	conductivity := 2.1695e-4 * math.Pow(kelvin, 0.84)
	reynolds := wind * size / viscosity
	forced := 0.8600 / math.Sqrt(reynolds) * density * wind * 1007 / math.Pow(0.71, 0.67)
	if turbulent && reynolds > 1.2e5 {
		forced = 0.0282 / math.Pow(reynolds, 0.2) * density * wind * 1007 / math.Pow(0.71, 0.4)
	}
	grashof := 9.8 / kelvin * warmer * size * size * size / (viscosity * viscosity) * sind(h.Tilt)
	free := 0.21 * math.Pow(grashof*0.71, 0.32) * conductivity / size
	return math.Cbrt(free*free*free + forced*forced*forced)
}
