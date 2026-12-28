package solarpv

import (
	"errors"
	"fmt"
	"math"
)

// Cover is the front of a panel. It lets through less light at a flat angle.
type Cover interface {
	// Transmits is the share of the direct light that gets through at an angle of
	// incidence, compared with light that falls straight on the panel.
	Transmits(angleOfIncidence float64) float64
}

// Glass is a cover by the physical model of De Soto et al. (2006).
type Glass struct {
	Refraction float64 // refractive index
	Extinction float64 // light lost in the glass, 1/m
	Thickness  float64 // m
	Coating    float64 // refractive index of an anti-reflective coating, 0 for none
}

// PlainGlass is 2 mm of glass without a coating.
func PlainGlass() Glass { return Glass{Refraction: 1.526, Extinction: 4, Thickness: 0.002} }

// Transmits implements [Cover].
func (g Glass) Transmits(angleOfIncidence float64) float64 {
	const air = 1.0
	first := g.Coating
	if first == 0 || near(first, air) {
		first = g.Refraction
	}
	if angleOfIncidence >= 90 && near(first, air) {
		return 0
	}
	cosine := math.Max(0, cosd(angleOfIncidence))
	s, p, straight, cosine := surface(air, first, cosine, 1, 1, 1, true)
	if !near(g.Refraction, first) {
		s, p, straight, cosine = surface(first, g.Refraction, cosine, s, p, straight, false)
	}
	depth := g.Extinction * g.Thickness
	through := math.Exp(-depth / cosine)
	return (s*through + p*through) / 2 / (straight * math.Exp(-depth))
}

// surface takes light from one material into the next. It returns the shares of
// both polarisations and of straight light that got through so far, and the
// cosine of the new angle. The second surface also sends light back to the first.
func surface(from, to, cosine, s, p, straight float64, first bool) (float64, float64, float64, float64) {
	sine := from / to * math.Sqrt(1-cosine*cosine)
	next := math.Sqrt(1 - sine*sine)
	backS := square((from*cosine - to*next) / (from*cosine + to*next))
	backP := square((from*next - to*cosine) / (from*next + to*cosine))
	back := square((from - to) / (from + to))
	if first {
		return 1 - backS, 1 - backP, 1 - back, next
	}
	return s * (1 - backS) / (1 - backS*(1-s)), p * (1 - backP) / (1 - backP*(1-p)),
		straight * (1 - back) / (1 - back*(1-straight)), next
}

func square(x float64) float64 { return x * x }

func near(a, b float64) bool { return math.Abs(a-b) <= 1e-8+1e-5*math.Abs(b) }

// ASHRAECover is a cover with one coefficient, usually 0.05.
type ASHRAECover float64

// Transmits implements [Cover].
func (b ASHRAECover) Transmits(angleOfIncidence float64) float64 {
	if math.Abs(angleOfIncidence) >= 90 {
		return 0
	}
	return math.Max(0, 1-float64(b)*(1/cosd(angleOfIncidence)-1))
}

// MartinRuizCover is a cover by the model of Martin and Ruiz (2001), usually with
// a coefficient of 0.16. A smaller number loses less light. It must be above 0.
type MartinRuizCover float64

// Transmits implements [Cover].
func (a MartinRuizCover) Transmits(angleOfIncidence float64) float64 {
	if math.Abs(angleOfIncidence) >= 90 {
		return 0
	}
	return (1 - math.Exp(-cosd(angleOfIncidence)/float64(a))) / (1 - math.Exp(-1/float64(a)))
}

// SandiaCover is a cover by the model of the Sandia laboratories: six coefficients
// for the powers of the angle in degrees.
type SandiaCover [6]float64

// Transmits implements [Cover]. The coefficients can give a little more than 1.
func (b SandiaCover) Transmits(angleOfIncidence float64) float64 {
	return math.Max(0, polynomial(angleOfIncidence, b[:]))
}

// SchlickCover is a simple cover without a coefficient.
type SchlickCover struct{}

// Transmits implements [Cover].
func (SchlickCover) Transmits(angleOfIncidence float64) float64 {
	if math.Abs(angleOfIncidence) >= 90 {
		return 0
	}
	return 1 - math.Pow(1-cosd(angleOfIncidence), 5)
}

// MeasuredCover is a cover from measurements, with straight lines between them. The
// angles must rise and start at 0.
type MeasuredCover []CoverPoint

// CoverPoint is one measurement of a [MeasuredCover].
type CoverPoint struct {
	Angle     float64 // degrees
	Transmits float64 // share of the light, compared with an angle of 0
}

// Transmits implements [Cover]. After the last measurement, the line goes on to 0 at
// 90 degrees.
func (m MeasuredCover) Transmits(angleOfIncidence float64) float64 {
	angle := math.Abs(angleOfIncidence)
	if len(m) == 0 || !(angle < 90) {
		return 0
	}
	before, after := m[0], CoverPoint{Angle: 90}
	for _, point := range m {
		if point.Angle > angle {
			after = point
			break
		}
		before = point
	}
	return math.Max(0, before.Transmits+(after.Transmits-before.Transmits)*(angle-before.Angle)/(after.Angle-before.Angle))
}

// Validate reports every value that is impossible.
func (m MeasuredCover) Validate() error {
	if len(m) == 0 || m[0].Angle != 0 {
		return errors.New("a measured cover starts at an angle of 0")
	}
	var errs []error
	for i, point := range m {
		errs = append(errs, within("angle of the cover", point.Angle, 0, 90), within("share that the cover transmits", point.Transmits, 0, 1.1))
		if i > 0 && !(point.Angle > m[i-1].Angle) {
			errs = append(errs, fmt.Errorf("angle %g of the cover does not come after %g", point.Angle, m[i-1].Angle))
		}
	}
	return errors.Join(errs...)
}
