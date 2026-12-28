package solarpv

import (
	"fmt"
	"math"
)

// Sunlight is the irradiance at the ground, in W/m².
type Sunlight struct {
	Global  float64 // on a horizontal surface (GHI)
	Direct  float64 // from the sun, on a surface that faces it (DNI)
	Diffuse float64 // from the sky, on a horizontal surface (DHI)
}

// Panel is the direction of a flat surface.
type Panel struct {
	Tilt    float64 // degrees from horizontal
	Azimuth float64 // degrees clockwise from north
}

// PanelIrradiance is the irradiance on a panel, in W/m².
type PanelIrradiance struct {
	Direct, Sky, Ground float64
}

// Diffuse is the light from the sky and the ground.
func (p PanelIrradiance) Diffuse() float64 { return p.Sky + p.Ground }

// Total is all light on the panel.
func (p PanelIrradiance) Total() float64 { return p.Direct + p.Diffuse() }

// SkyLight is the diffuse light of the sky on a panel, in W/m². The parts are 0
// for a model that has none.
type SkyLight struct {
	Total     float64
	Even      float64 // the same from the whole sky
	AroundSun float64
	Horizon   float64 // can be negative
}

// SkyModel says how the diffuse light is spread over the sky.
type SkyModel int

// The sky models. Perez is the most detailed. EvenSky gives the least light on a
// panel that faces the sun.
const (
	EvenSky   SkyModel = iota // Liu and Jordan (1963), "isotropic"
	HayDavies                 // Hay and Davies (1980)
	Reindl                    // Reindl, Beckman and Duffie (1990)
	Klucher                   // Klucher (1979)
	Perez                     // Perez et al. (1990), all sites composite
)

var skyModelNames = [...]string{"even sky", "Hay-Davies", "Reindl", "Klucher", "Perez"}

func (m SkyModel) known() bool { return m >= 0 && int(m) < len(skyModelNames) }

func (m SkyModel) String() string {
	if !m.known() {
		return fmt.Sprintf("SkyModel(%d)", int(m))
	}
	return skyModelNames[m]
}

// Facing is the cosine of the angle between the sun and the normal of the panel.
// It is negative when the sun is behind the panel.
func (p Panel) Facing(sun SunPosition) float64 {
	cosine := cosd(p.Tilt)*cosd(sun.ApparentZenith) +
		sind(p.Tilt)*sind(sun.ApparentZenith)*cosd(sun.Azimuth-p.Azimuth)
	return math.Min(math.Max(cosine, -1), 1)
}

// AngleOfIncidence is the angle between the sun and the normal of the panel.
func (p Panel) AngleOfIncidence(sun SunPosition) float64 {
	return math.Acos(p.Facing(sun)) / radian
}

// Irradiance is the light on the panel. Albedo is the share of the light that the
// ground reflects, for example 0.2 for grass and 0.65 for snow.
func (p Panel) Irradiance(sun SunPosition, light Sunlight, extraterrestrial, albedo float64, model SkyModel) PanelIrradiance {
	return PanelIrradiance{
		Direct: math.Max(light.Direct*p.Facing(sun), 0),
		Sky:    p.SkyLight(sun, light, extraterrestrial, model).Total,
		Ground: light.Global * albedo * (1 - cosd(p.Tilt)) / 2,
	}
}

// SkyLight is the diffuse light from the sky on the panel. An unknown model gives
// a result that is not a number.
func (p Panel) SkyLight(sun SunPosition, light Sunlight, extraterrestrial float64, model SkyModel) SkyLight {
	visible := (1 + cosd(p.Tilt)) / 2 // the share of the sky that the panel sees
	facing := math.Max(p.Facing(sun), 0)
	zenith, diffuse := sun.ApparentZenith, light.Diffuse
	switch model {
	case EvenSky:
		return SkyLight{Total: diffuse * visible, Even: diffuse * visible}
	case HayDavies:
		clear := light.Direct / extraterrestrial
		even := math.Max(diffuse*(1-clear)*visible, 0)
		around := math.Max(diffuse*clear*facing/math.Max(cosd(zenith), 0.01745), 0)
		return SkyLight{Total: even + around, Even: even, AroundSun: around}
	case Reindl:
		clear := light.Direct / extraterrestrial
		share := 0.0
		if light.Global != 0 {
			share = math.Max(light.Direct*cosd(zenith), 0) / light.Global
		}
		even := diffuse * (1 - clear) * visible
		around := diffuse * clear * facing / math.Max(cosd(zenith), 0.01745)
		horizon := even * math.Sqrt(share) * math.Pow(sind(p.Tilt/2), 3)
		return SkyLight{Total: even + around + horizon, Even: even, AroundSun: around, Horizon: horizon}
	case Klucher:
		clear := 0.0 // without global light the sky counts as overcast
		if light.Global != 0 {
			clear = 1 - square(diffuse/light.Global)
		}
		return SkyLight{Total: diffuse * visible * (1 + clear*math.Pow(sind(p.Tilt/2), 3)) *
			(1 + clear*facing*facing*math.Pow(sind(zenith), 3))}
	case Perez:
		return perez(p.Tilt, visible, facing, zenith, light, extraterrestrial)
	}
	nan := math.NaN()
	return SkyLight{nan, nan, nan, nan}
}

// The coefficients of Perez et al. (1990) for eight classes of sky, from overcast
// to clear: three for the light around the sun and three for the horizon.
var perezCoefficients = [8][6]float64{
	{-0.008, 0.588, -0.062, -0.060, 0.072, -0.022},
	{0.130, 0.683, -0.151, -0.019, 0.066, -0.029},
	{0.330, 0.487, -0.221, 0.055, -0.064, -0.026},
	{0.568, 0.187, -0.295, 0.109, -0.152, -0.014},
	{0.873, -0.392, -0.362, 0.226, -0.462, 0.001},
	{1.132, -1.237, -0.412, 0.288, -0.823, 0.056},
	{1.060, -1.600, -0.359, 0.264, -1.127, 0.131},
	{0.678, -0.327, -0.250, 0.156, -1.377, 0.251},
}

func perez(tilt, visible, facing, zenith float64, light Sunlight, extraterrestrial float64) SkyLight {
	if zenith > 90 || light.Diffuse == 0 {
		return SkyLight{}
	}
	z := zenith * radian
	brightness := light.Diffuse * AirMass(zenith) / extraterrestrial
	clearness := ((light.Diffuse+light.Direct)/light.Diffuse + 1.041*z*z*z) / (1 + 1.041*z*z*z)
	if math.IsNaN(clearness) || clearness < 0 {
		nan := math.NaN()
		return SkyLight{nan, nan, nan, nan}
	}
	class := 0
	for _, limit := range [...]float64{1.065, 1.23, 1.5, 1.95, 2.8, 4.5, 6.2} {
		if clearness >= limit {
			class++
		}
	}
	c := perezCoefficients[class]
	sunShare := math.Max(c[0]+c[1]*brightness+c[2]*z, 0)
	horizonShare := c[3] + c[4]*brightness + c[5]*z
	sky := SkyLight{
		Even:      light.Diffuse * (1 - sunShare) * visible,
		AroundSun: light.Diffuse * sunShare * facing / math.Max(cosd(zenith), cosd(85)),
		Horizon:   light.Diffuse * horizonShare * sind(tilt),
	}
	sky.Total = math.Max(sky.Even+sky.AroundSun+sky.Horizon, 0)
	if sky.Total == 0 {
		return SkyLight{}
	}
	return sky
}
