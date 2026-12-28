package solarpv

import (
	"errors"
	"math"
)

// Spectrum corrects for the colours of the light. The cells use some colours better
// than others, and the air changes the mix.
type Spectrum interface {
	// Factor is the current compared with the one under the standard spectrum. The
	// air mass is the one at the pressure of the place. Water is the depth of the
	// water in the air above the place in cm, from [Weather].
	Factor(airMass, water float64) float64
	Validate() error
}

// SandiaSpectrum is the correction of the Sandia laboratories: five coefficients for
// the powers of the air mass. It does not use the water.
type SandiaSpectrum [5]float64

// Factor implements [Spectrum].
func (s SandiaSpectrum) Factor(airMass, _ float64) float64 {
	if math.IsNaN(airMass) { // the sun is below the horizon
		return 0
	}
	return math.Max(0, polynomial(airMass, s[:]))
}

// Validate implements [Spectrum].
func (s SandiaSpectrum) Validate() error {
	return within("spectrum at an air mass of 1.5", polynomial(1.5, s[:]), 0.5, 1.5)
}

// WaterSpectrum is the correction of First Solar (Lee and Panchula, 2016) for the
// air mass and the water in the air.
type WaterSpectrum [6]float64

// CdTeSpectrum is for cells of cadmium telluride.
func CdTeSpectrum() WaterSpectrum {
	return WaterSpectrum{0.86273, -0.038948, -0.012506, 0.098871, 0.084658, -0.0042948}
}

// MonoSpectrum is for cells of monocrystalline silicon.
func MonoSpectrum() WaterSpectrum {
	return WaterSpectrum{0.85914, -0.020880, -0.0058853, 0.12029, 0.026814, -0.0017810}
}

// PolySpectrum is for cells of polycrystalline silicon.
func PolySpectrum() WaterSpectrum {
	return WaterSpectrum{0.84090, -0.027539, -0.0079224, 0.13570, 0.038024, -0.0021218}
}

// CIGSSpectrum is for cells of copper indium gallium selenide.
func CIGSSpectrum() WaterSpectrum {
	return WaterSpectrum{0.85252, -0.022314, -0.0047216, 0.13666, 0.013342, -0.0008945}
}

// AmorphousSpectrum is for cells of amorphous silicon.
func AmorphousSpectrum() WaterSpectrum {
	return WaterSpectrum{1.12094, -0.047620, -0.0083627, -0.10443, 0.098382, -0.0033818}
}

// Factor implements [Spectrum]. The model was made for 0.1 to 8 cm of water and air
// masses from 0.58 to 10. Values outside count as the nearest of these.
func (s WaterSpectrum) Factor(airMass, water float64) float64 {
	if math.IsNaN(airMass) { // the sun is below the horizon
		airMass = 10
	}
	m, w := math.Min(math.Max(airMass, 0.58), 10), math.Min(math.Max(water, 0.1), 8)
	return s[0] + s[1]*m + s[2]*w + s[3]*math.Sqrt(m) + s[4]*math.Sqrt(w) + s[5]*m/math.Sqrt(w)
}

// Validate implements [Spectrum].
func (s WaterSpectrum) Validate() error {
	return within("spectrum at an air mass of 1.5 and 1.42 cm of water", s.Factor(1.5, 1.42), 0.5, 1.5)
}

func (WaterSpectrum) needsWater() {}

// WaterFromHumidity is the water in the air above a place in cm, from the
// temperature of the air in °C and the relative humidity in percent near the ground
// (Gueymard, 1994).
func WaterFromHumidity(air, humidity float64) float64 {
	kelvin := air + freezing
	relative := kelvin / freezing
	height := 0.4976 + 1.5265*relative + math.Exp(13.6897*relative-14.9188*relative*relative*relative)
	pressure := math.Exp(22.330 - 49.140*(100/kelvin) - 10.922*square(100/kelvin) - 0.39015*kelvin/100)
	return math.Max(0.1, 0.1*height*216.7*humidity/(100*kelvin)*pressure)
}

// polynomial adds the coefficients times the powers of x, from the power 0.
func polynomial(x float64, coefficients []float64) float64 {
	sum := 0.0
	for i := len(coefficients) - 1; i >= 0; i-- {
		sum = sum*x + coefficients[i]
	}
	return sum
}

var errNoWater = errors.New("the spectrum of an array needs the water in the air")
