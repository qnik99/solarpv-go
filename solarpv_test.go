package solarpv

import (
	"math"
	"strings"
	"testing"
	"time"
)

// The worked example in the report of the algorithm, NREL/TP-560-34302, table
// A5.1. It does not come from pvlib.
func TestSunMatchesPublishedExample(t *testing.T) {
	moment := time.Date(2003, 10, 17, 12, 30, 30, 0, time.FixedZone("", -7*3600))
	sun := SunAt(moment, Place{39.742476, -105.1786, 1830.14}, Air{82000, 11})
	for _, c := range []struct {
		name      string
		got, want float64
	}{
		{"zenith", sun.ApparentZenith, 50.11162},
		{"azimuth", sun.Azimuth, 194.34024},
		{"incidence on a slope", Panel{30, 170}.AngleOfIncidence(sun), 25.18700},
	} {
		if math.Abs(c.got-c.want) > 0.00001 {
			t.Errorf("%s is %.6f, the report has %.5f", c.name, c.got, c.want)
		}
	}
}

func TestSunIgnoresTimeZone(t *testing.T) {
	moment := time.Date(2027, 6, 21, 23, 30, 0, 0, time.UTC)
	place := Place{52.23, 21.01, 110}
	there := moment.In(time.FixedZone("", 14*3600)) // already the next day there
	if SunAt(moment, place, Air{}) != SunAt(there, place, Air{}) || Extraterrestrial(moment) != Extraterrestrial(there) {
		t.Error("the same moment in another time zone gives another sun")
	}
}

// pvlib gives "not a number" here. No diffuse light simply gives no sky light.
func TestNoDiffuseLight(t *testing.T) {
	sun := SunPosition{ApparentZenith: 60, Azimuth: 180}
	for model := EvenSky; model <= PerezDriesse; model++ {
		if sky := (Panel{30, 180}).SkyLight(sun, Sunlight{}, 1360, model); sky != (SkyLight{}) {
			t.Errorf("%s: %+v without light", model, sky)
		}
	}
	if sky := (Panel{30, 180}).SkyLight(sun, Sunlight{Diffuse: 100}, 1360, Klucher); math.IsNaN(sky.Total) || math.IsInf(sky.Total, 0) {
		t.Errorf("Klucher without global light: %+v", sky)
	}
	if !math.IsNaN((Panel{30, 180}).SkyLight(sun, Sunlight{100, 0, 100}, 1360, SkyModel(99)).Total) {
		t.Error("an unknown sky model gives a number")
	}
}

func TestRunRefusesWrongValues(t *testing.T) {
	noon := Weather{Time: time.Date(2027, 6, 21, 11, 0, 0, 0, time.UTC), Light: Sunlight{800, 700, 150}, Air: 20, Wind: 3}
	if _, err := chainSystems()[0].Run([]Weather{noon}); err != nil {
		t.Fatal(err)
	}
	for want, change := range map[string]func(*System, *Weather){
		"latitude":                     func(s *System, _ *Weather) { s.Place.Latitude = 91 },
		"albedo":                       func(s *System, _ *Weather) { s.Albedo = 20 },
		"sky model":                    func(s *System, _ *Weather) { s.Sky = 42 },
		"no arrays":                    func(s *System, _ *Weather) { s.Arrays = nil },
		"tilt":                         func(s *System, _ *Weather) { s.Arrays[0].Mount = Panel{Tilt: math.NaN()} },
		"temperature coefficient":      func(s *System, _ *Weather) { s.Arrays[0].Source = Rated{Power: 9000, Temperature: -0.35} },
		"no inverter":                  func(s *System, _ *Weather) { s.Inverter = nil },
		"no mount":                     func(s *System, _ *Weather) { s.Arrays[0].Mount = nil },
		"no source":                    func(s *System, _ *Weather) { s.Arrays[0].Source = nil },
		"no cover":                     func(s *System, _ *Weather) { s.Arrays[0].Cover = nil },
		"no heating model":             func(s *System, _ *Weather) { s.Arrays[0].Heating = nil },
		"DC limit":                     func(s *System, _ *Weather) { s.Inverter = RatedInverter{} },
		"weather 1: no time":           func(_ *System, w *Weather) { w.Time = time.Time{} },
		"weather 1: global irradiance": func(_ *System, w *Weather) { w.Light.Global = math.NaN() },
		"weather 1: wind":              func(_ *System, w *Weather) { w.Wind = -1 },
	} {
		system, wrong := chainSystems()[0], noon
		change(&system, &wrong)
		if out, err := system.Run([]Weather{noon, wrong}); err == nil || out != nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: result %v, error %v", want, out, err)
		}
	}
}

func TestInverterForAC(t *testing.T) {
	if power := InverterForAC(5000).AC([]DC{{Power: 20000}}); math.Abs(power-5000) > 1e-9 {
		t.Errorf("an inverter of 5000 W gives %g W", power)
	}
}

func TestCosTurns(t *testing.T) {
	for i := range 200_001 {
		turns := float64(i-100_000) / 8192 // exact in binary
		if got, want := cosTurns(turns), math.Cos(2*math.Pi*math.Remainder(turns, 1)); math.Abs(got-want) > 1e-15 {
			t.Fatalf("cosine of %g turns is %g, not %g", turns, got, want)
		}
	}
}
