package solarpv

import (
	"errors"
	"math"
)

// HuldModule is an array by the model of Huld et al. (2011), which PVGIS uses. Its
// temperature is the one of the back of the module.
type HuldModule struct {
	Power float64    // W at 1000 W/m² and 25 °C
	K     [6]float64 // as shares of the power
}

// The coefficients of PVGIS 5 for crystalline silicon, CIS and cadmium telluride.
var (
	HuldSilicon = [6]float64{-0.017237, -0.040465, -0.004702, 0.000149, 0.000170, 0.000005}
	HuldCIS     = [6]float64{-0.005554, -0.038724, -0.003723, -0.000905, -0.001256, 0.000001}
	HuldCdTe    = [6]float64{-0.046689, -0.072844, -0.002262, 0.000276, 0.000159, -0.000006}
)

// DC implements [Source].
func (m HuldModule) DC(irradiance, cellTemperature float64) DC {
	suns, warmer := irradiance/1000, cellTemperature-25
	if !(suns > 0) {
		return DC{}
	}
	l, k := math.Log(suns), m.K
	return DC{Power: math.Max(0, m.Power*suns*(1+k[0]*l+k[1]*l*l+k[2]*warmer+k[3]*warmer*l+k[4]*warmer*l*l+k[5]*warmer*warmer))}
}

// Validate implements [Source].
func (m HuldModule) Validate() error {
	return errors.Join(above("power", m.Power), within("change of the power with the temperature", m.K[2], -0.02, 0.005))
}

func (HuldModule) noVoltage() {}

// ADRModule is an array by the model of Driesse and Stein (2020), "ADR", whose five
// values come from measurements of the efficiency.
type ADRModule struct {
	Power       float64 // W at 1000 W/m² and 25 °C, when Scale is 1
	Scale       float64 // k_a, usually about 1
	Dark        float64 // k_d, usually about -6
	Temperature float64 // tc_d, usually about 0.02
	Series      float64 // k_rs, usually about 0.05
	Shunt       float64 // k_rsh, usually about 0.10
}

// DC implements [Source].
func (m ADRModule) DC(irradiance, cellTemperature float64) DC {
	suns := irradiance / 1000
	if !(suns > 0) {
		return DC{}
	}
	dark := math.Pow(10, m.Dark+(cellTemperature-25)*m.Temperature)
	v := math.Log(suns/dark+1) / math.Log(1/math.Pow(10, m.Dark)+1)
	return DC{Power: math.Max(0, m.Power*suns*m.Scale*((1+m.Series+m.Shunt)*v-m.Series*suns-m.Shunt*v*v))}
}

// Validate implements [Source].
func (m ADRModule) Validate() error {
	return errors.Join(above("power", m.Power), within("scale", m.Scale, 0.1, 100), within("dark irradiance", m.Dark, -20, 0),
		within("change of the dark irradiance", m.Temperature, -0.1, 0.1), within("series loss", m.Series, 0, 1), within("shunt loss", m.Shunt, 0, 1))
}

func (ADRModule) noVoltage() {}

// Transformer takes its losses from the AC power, also at night.
type Transformer struct {
	Rating float64 // VA, 0 for no transformer
	NoLoad float64 // loss without load, as a share of the rating, for example 0.002
	Load   float64 // more loss at full load, as a share of the rating, for example 0.01
}

// Out is the power in W that comes out for the power that goes in.
func (t Transformer) Out(power float64) float64 {
	if t.Rating == 0 {
		return power
	}
	// In = out + the loss without load + the loss with load, which grows with the square.
	missing := t.NoLoad - power/t.Rating
	return 2 * missing / (-1 - math.Sqrt(1-4*t.Load*missing)) * t.Rating
}

func (t Transformer) validate() error {
	return errors.Join(notBelow("rating of the transformer", t.Rating), within("loss without load", t.NoLoad, 0, 0.2), within("loss with load", t.Load, 0, 0.2))
}

// WaterAlbedo is the share of the light that a lake or river reflects, by Dvoracek and
// Hannabas (1990). Colour and waves are 0.13 and 0.29 for clear water without waves.
// Waves up to 2.5 cm have 0.16 and 0.70, larger ones 0.23 and 1.25, and whitecaps 0.30
// and 2.0.
func WaterAlbedo(elevation, colour, waves float64) float64 {
	return math.Pow(colour, waves*sind(math.Max(elevation, 0))+1)
}
