package solarpv

import (
	"math"
	"time"
)

// ClearSky is the light under a sky without clouds, by Ineichen and Perez (2002).
// The turbidity by Linke says how hazy the air is: about 2 in clean cold air, 3 in the
// country, and 4 to 6 in a city or in humid summer air. It comes from a
// [MonthlyTurbidity] or from [Haze].
func ClearSky(sun SunPosition, place Place, turbidity, extraterrestrial float64) Sunlight {
	cosine := cosd(sun.ApparentZenith)
	if sun.ApparentZenith >= 90 {
		return Sunlight{}
	}
	mass := AbsoluteAirMass(AirMass(sun.ApparentZenith), PressureAt(place.Altitude))
	high, higher := math.Exp(-place.Altitude/8000), math.Exp(-place.Altitude/1250)
	global := (5.09e-05*place.Altitude + 0.868) * extraterrestrial * cosine *
		math.Exp(-(3.92e-05*place.Altitude+0.0387)*mass*(high+higher*(turbidity-1)))
	direct := extraterrestrial * (0.664 + 0.163/high) * math.Exp(-0.09*mass*(turbidity-1))
	most := global * math.Max(0, (1-(0.1-0.2*math.Exp(-turbidity))/(0.1+0.882/high))/cosine)
	direct = math.Min(direct, most)
	return Sunlight{Global: global, Direct: direct, Diffuse: global - direct*cosine}
}

// ClearSkyHaurwitz is the global horizontal irradiance under a sky without clouds, by
// Haurwitz (1945). It needs nothing but the sun.
func ClearSkyHaurwitz(sun SunPosition) float64 {
	cosine := cosd(sun.ApparentZenith)
	if sun.ApparentZenith >= 90 {
		return 0
	}
	return 1098 * cosine * math.Exp(-0.059/cosine)
}

// MonthlyTurbidity is the turbidity of a place in the middle of each month, from
// January to December.
type MonthlyTurbidity [12]float64

// At is the turbidity on a day in universal time, on a straight line between the
// middles of the months.
func (m MonthlyTurbidity) At(t time.Time) float64 {
	t = t.UTC()
	year, month, _ := t.Date()
	first := time.Date(year, month, 1, 0, 0, 0, 0, time.UTC)
	days := func(month time.Time) float64 { return month.AddDate(0, 1, 0).Sub(month).Hours() / 24 }
	past := float64(t.YearDay()-first.YearDay()) + 1 - days(first)/2 // days after the middle of the month
	other := first.AddDate(0, 1, 0)
	if past < 0 {
		other = first.AddDate(0, -1, 0)
	}
	share := math.Abs(past) / ((days(first) + days(other)) / 2)
	return m[month-1]*(1-share) + m[other.Month()-1]*share
}

// Haze is what dims the light of the sun on a day without clouds: water and dust.
type Haze struct {
	Water    float64 // cm of water in the air above the place, see [WaterFromHumidity]
	Depth    float64 // optical depth of the dust for light of 500 nm, about 0.05 to 0.5
	Exponent float64 // by Ångström: how much more the dust dims blue light, about 1.14
}

// DepthAt is the optical depth of the dust for light of a wavelength in nm.
func (h Haze) DepthAt(wavelength float64) float64 {
	return h.Depth * math.Pow(wavelength/500, -h.Exponent)
}

// mean is the depth of the dust for all light, by Bird and Hulstrom (1980).
func (h Haze) mean() float64 { return 0.27583*h.DepthAt(380) + 0.35*h.DepthAt(500) }

// Turbidity is the turbidity by Linke, by Kasten (1996). An absolute air mass of 2 is
// usual.
func (h Haze) Turbidity(absoluteAirMass float64) float64 {
	clean := -0.101 + 0.235*math.Pow(absoluteAirMass, -0.16)
	water := 0.112 * math.Pow(absoluteAirMass, -0.55) * math.Pow(h.Water, 0.34)
	return (9.4 + 0.9*absoluteAirMass) * (clean + water + h.mean())
}

// ClearSkySolis is the light under a sky without clouds by the simplified Solis model
// (Ineichen, 2008). It suits a depth of up to 0.45 at 700 nm and 0.2 to 10 cm of water.
func (h Haze) ClearSkySolis(sun SunPosition, pressure, extraterrestrial float64) Sunlight {
	sine := cosd(sun.ApparentZenith)
	if sun.ApparentZenith >= 90 {
		return Sunlight{}
	}
	water, a := math.Max(h.Water, 0.2), h.DepthAt(700)
	w, p := math.Log(water), math.Log(pressure/StandardPressure)
	top := extraterrestrial * (0.12*math.Pow(water, 0.56)*a*a + 0.97*math.Pow(water, 0.032)*a + 1.08*math.Pow(water, 0.0051) + 0.071*p)

	direct := (1.82+0.056*w+0.0071*w*w)*a + 0.33 + 0.045*w + 0.0096*w*w + (0.0089*water+0.13)*p
	directPower := (0.00925*a*a+0.0148*a-0.0172)*w - 0.7565*a*a + 0.5057*a + 0.4557
	global := (1.24+0.047*w+0.0061*w*w)*a + 0.27 + 0.043*w + 0.0090*w*w + (0.0079*water+0.1)*p
	globalPower := -0.0147*w - 0.3079*a*a + 0.2846*a + 0.3798
	diffusePower := -0.337*a*a + 0.63*a + 0.116 + p/(18+152*a)
	var diffuse float64
	if a < 0.05 {
		diffuse = polynomial(a, []float64{0.0042*water + 3.12, 0.092*water - 8.86, -0.23*water + 74.8, -3.11*water + 79.4, 86*water - 13800}) -
			0.83*math.Pow(1+a, -17.2)*p
	} else {
		diffuse = polynomial(a, []float64{0.0057*water + 2.94, 0.0554*water - 5.71, -0.134*water + 15.5, 0.27*water - 20.7, -0.21*water + 11.6}) -
			0.71*math.Pow(1+a, -15.0)*p
	}
	return Sunlight{
		Global:  top * math.Exp(-global/math.Pow(sine, globalPower)) * sine,
		Direct:  top * math.Exp(-direct/math.Pow(sine, directPower)),
		Diffuse: top * math.Exp(-diffuse/math.Pow(sine, diffusePower)),
	}
}

// ClearSkyBird is the light under a sky without clouds by the model of Bird and
// Hulstrom (1981), with 0.3 cm of ozone. Albedo is the share that the ground reflects.
func (h Haze) ClearSkyBird(sun SunPosition, pressure, extraterrestrial, albedo float64) Sunlight {
	const ozoneDepth, forward = 0.3, 0.85 // cm, and the share of the light that dust scatters forward
	cosine := cosd(sun.ApparentZenith)
	if sun.ApparentZenith >= 90 {
		return Sunlight{}
	}
	mass := AirMass(sun.ApparentZenith)
	air := AbsoluteAirMass(mass, pressure)
	molecules := math.Exp(-0.0903 * math.Pow(air, 0.84) * (1 + air - math.Pow(air, 1.01)))
	o := ozoneDepth * mass
	ozone := 1 - 0.1611*o*math.Pow(1+139.48*o, -0.3034) - 0.002715*o/(1+0.044*o+0.0003*o*o)
	gases := math.Exp(-0.0127 * math.Pow(air, 0.26))
	w := mass * h.Water
	water := 1 - 2.4959*w/(math.Pow(1+79.034*w, 0.6828)+6.385*w)
	a := h.mean()
	dust := math.Exp(-math.Pow(a, 0.873) * (1 + a - math.Pow(a, 0.7088)) * math.Pow(mass, 0.9108))
	absorbed := 1 - 0.1*(1-mass+math.Pow(mass, 1.06))*(1-dust)

	direct := 0.9662 * extraterrestrial * dust * water * gases * ozone * molecules
	scattered := extraterrestrial * cosine * 0.79 * ozone * gases * water * absorbed *
		(0.5*(1-molecules) + forward*(1-dust/absorbed)) / (1 - mass + math.Pow(mass, 1.02))
	// The light goes to and fro between the ground and the sky.
	global := (direct*cosine + scattered) / (1 - albedo*(0.0685+(1-forward)*(1-dust/absorbed)))
	return Sunlight{Global: global, Direct: direct, Diffuse: global - direct*cosine}
}
