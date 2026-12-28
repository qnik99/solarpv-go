package solarpv

import (
	"fmt"
	"math"
	"time"
)

// SplitModel estimates the direct and diffuse parts of a global horizontal
// irradiance from how clear the sky is.
type SplitModel int

// The models for one moment. [SplitSeries] is better for measured series.
const (
	Erbs           SplitModel = iota // Erbs, Klein and Duffie (1982)
	ErbsDriesse                      // the same without steps, Driesse (2024)
	OrgillHollands                   // Orgill and Hollands (1977)
	Boland                           // Boland, Scott and Luther (2001)
	Louche                           // Louche et al. (1991)
)

var splitModelNames = [...]string{"Erbs", "Erbs-Driesse", "Orgill-Hollands", "Boland", "Louche"}

func (m SplitModel) String() string {
	if m < 0 || int(m) >= len(splitModelNames) {
		return fmt.Sprintf("SplitModel(%d)", int(m))
	}
	return splitModelNames[m]
}

// ClearnessIndex is the share of the extraterrestrial irradiance that reaches a
// horizontal surface, from 0 to 1.
func ClearnessIndex(global, zenith, extraterrestrial float64) float64 {
	return clearness(global, zenith, extraterrestrial, 1)
}

func clearness(global, zenith, extraterrestrial, most float64) float64 {
	return math.Min(math.Max(global/(extraterrestrial*math.Max(cosd(zenith), 0.065)), 0), most)
}

// SplitGlobal is the model of [Erbs].
func SplitGlobal(global, zenith, extraterrestrial float64) Sunlight {
	return Erbs.Split(global, zenith, extraterrestrial)
}

// Split splits the global irradiance. Above a zenith of 87 degrees, and 90 for
// [Louche], all light counts as diffuse. An unknown model gives a result that is not a
// number.
func (m SplitModel) Split(global, zenith, extraterrestrial float64) Sunlight {
	k := ClearnessIndex(global, zenith, extraterrestrial)
	var share float64 // of the diffuse light
	switch m {
	case Erbs:
		share = 1 - 0.09*k
		if k > 0.8 {
			share = 0.165
		} else if k > 0.22 {
			share = 0.9511 - 0.1604*k + 4.388*k*k - 16.638*k*k*k + 12.336*k*k*k*k
		}
	case ErbsDriesse:
		share = 1 - 0.09*k
		if k > 0.792 {
			share = 0.165
		} else if k > 0.216 {
			share = polynomial(k, []float64{0.946296633571001, -0.11390583806313881, 4.246926715218317, -16.470508424697307, 12.26911439571261})
		}
	case OrgillHollands:
		share = 1 - 0.249*k
		if k > 0.75 {
			share = 0.177
		} else if k >= 0.35 {
			share = 1.557 - 1.84*k
		}
	case Boland:
		share = 1 / (1 + math.Exp(8.645*(k-0.613)))
	case Louche:
		k = clearness(global, zenith, extraterrestrial, 2)
		direct := polynomial(k, []float64{0.002, -0.059, 0.994, -5.205, 15.307, -10.627}) * extraterrestrial
		return withDirect(global, direct, zenith, 90)
	default:
		nan := math.NaN()
		return Sunlight{nan, nan, nan}
	}
	light := withDirect(global, (global-share*global)/cosd(zenith), zenith, 87)
	if light.Direct > 0 {
		light.Diffuse = share * global
	}
	return light
}

// withDirect adds the diffuse light. When the sun is too low or a value impossible,
// all light is diffuse.
func withDirect(global, direct, zenith, lowest float64) Sunlight {
	if zenith > lowest || global < 0 || !(direct >= 0) {
		return Sunlight{Global: global, Diffuse: global}
	}
	return Sunlight{Global: global, Direct: direct, Diffuse: global - direct*cosd(zenith)}
}

// GlobalLight is a measured global horizontal irradiance.
type GlobalLight struct {
	Time   time.Time
	Global float64 // W/m²
	Zenith float64 // of the sun, degrees, without refraction
	Water  float64 // cm of water in the air above the place, 0 when not known
}

// SplitSeries splits a series of global irradiances by the DIRINT model (Perez et al.,
// 1992). It also uses how much the light changes from one moment to the next, so the
// moments must be in order and evenly spaced. One hour suits it best. Above a zenith of
// 87 degrees all light counts as diffuse.
func SplitSeries(moments []GlobalLight, pressure float64) []Sunlight {
	type sky struct{ direct, clear float64 }
	skies := make([]sky, len(moments))
	for i, m := range moments {
		direct, k, mass := disc(m, pressure)
		skies[i] = sky{direct, math.Min(math.Max(k/(1.031*math.Exp(-1.4/(0.9+9.4/mass))+0.1), 0), 1)}
	}
	out := make([]Sunlight, len(moments))
	for i, m := range moments {
		change, neighbours := 0.0, 0
		for _, j := range [2]int{i - 1, i + 1} {
			if j >= 0 && j < len(skies) && !math.IsNaN(skies[j].clear) {
				change += math.Abs(skies[i].clear - skies[j].clear)
				neighbours++
			}
		}
		steady := 6 // nothing to compare with
		if neighbours > 0 {
			steady = class(change/float64(neighbours), 0.015, 0.035, 0.07, 0.15, 0.3)
		}
		water := 4
		if m.Water > 0 {
			water = class(m.Water, 1, 2, 3)
		}
		if m.Zenith > 87 || math.IsNaN(skies[i].clear) {
			out[i] = Sunlight{Global: m.Global, Diffuse: m.Global}
			continue
		}
		factor := dirintFactors[class(skies[i].clear, 0.24, 0.4, 0.56, 0.7, 0.8)][class(m.Zenith, 25, 40, 55, 70, 80)][steady][water]
		out[i] = withDirect(m.Global, skies[i].direct*factor, m.Zenith, 87)
	}
	return out
}

// SplitDISC splits one global irradiance by the DISC model (Maxwell, 1987), the first
// step of [SplitSeries]. Above a zenith of 87 degrees all light counts as diffuse.
func SplitDISC(moment GlobalLight, pressure float64) Sunlight {
	direct, _, _ := disc(moment, pressure)
	return withDirect(moment.Global, direct, moment.Zenith, 87)
}

func disc(m GlobalLight, pressure float64) (direct, k, mass float64) {
	top := Extraterrestrial(m.Time) / SolarConstant * 1370
	k = ClearnessIndex(m.Global, m.Zenith, top)
	if m.Zenith > 90 {
		return 0, k, math.NaN()
	}
	mass = math.Min(12, AbsoluteAirMass(1/(cosd(m.Zenith)+0.15*math.Pow(93.885-m.Zenith, -1.253)), pressure))
	a, b, c := 0.512+k*(-1.56+k*(2.286-2.222*k)), 0.37+0.962*k, -0.28+k*(0.932-2.048*k)
	if k > 0.6 {
		a, b, c = -5.743+k*(21.77+k*(-27.49+11.56*k)), 41.4+k*(-118.5+k*(66.05+31.9*k)), -47.01+k*(184.2+k*(-222+73.81*k))
	}
	clear := polynomial(mass, []float64{0.866, -0.122, 0.0121, -0.000653, 1.4e-05})
	direct = (clear - a - b*math.Exp(c*mass)) * top
	if m.Zenith > 87 || m.Global < 0 || direct < 0 {
		direct = 0
	}
	return direct, k, mass
}

// class is the number of limits that a value reaches.
func class(value float64, limits ...float64) int {
	n := 0
	for _, limit := range limits {
		if value >= limit {
			n++
		}
	}
	return n
}

// WaterFromDewPoint is the water in the air above a place in cm, from the dew point
// near the ground in °C, as [SplitSeries] was made with.
func WaterFromDewPoint(dewPoint float64) float64 { return math.Exp(0.07*dewPoint - 0.075) }

// LightFromPanel finds the light at the ground from the total irradiance that a sensor
// measures on a panel, by Driesse et al. (2023). It looks for the global irradiance
// that [ErbsDriesse] and [PerezDriesse] turn into the measured one. It says false when
// there is none, for example because the sun is below the horizon.
func LightFromPanel(measured float64, panel Panel, sun SunPosition, extraterrestrial, albedo float64) (Sunlight, bool) {
	if measured <= 0 {
		return Sunlight{}, true
	}
	light := func(global float64) (Sunlight, float64) {
		split := ErbsDriesse.Split(global, sun.ApparentZenith, extraterrestrial)
		return split, panel.Irradiance(sun, split, extraterrestrial, albedo, PerezDriesse).Total() - measured
	}
	low, high := 0.0, math.Max(10, 1.25*extraterrestrial*cosd(sun.ApparentZenith))
	if _, over := light(high); !(over >= 0) {
		return Sunlight{}, false
	}
	for high-low > 1e-6 {
		middle := (low + high) / 2
		if _, over := light(middle); over < 0 {
			low = middle
		} else {
			high = middle
		}
	}
	found, _ := light((low + high) / 2)
	return found, true
}
