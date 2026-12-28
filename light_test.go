package solarpv

import (
	"math"
	"testing"
	"time"
)

func TestClearSkyMatchesPvlib(t *testing.T) {
	c := compare(t)
	near := func(name string, got Sunlight, r row) {
		t.Helper()
		if r["zenith"] >= 90 { // pvlib has numbers for some of them only
			if got.Global > 1e-9 || got.Direct > 1e-9 || got.Diffuse > 1e-9 || math.IsNaN(got.Global+got.Direct+got.Diffuse) {
				t.Errorf("%s: %+v without sun", name, got)
			}
			return
		}
		c.near(name+", global", got.Global, r[name+"_ghi"], 1e-8, r)
		c.near(name+", direct", got.Direct, r[name+"_dni"], 1e-8, r)
		c.near(name+", diffuse", got.Diffuse, r[name+"_dhi"], 1e-8, r)
	}
	for _, r := range reference(t, "clear") {
		sun := SunPosition{ApparentZenith: r["zenith"]}
		haze := Haze{Water: r["water"], Depth: r["depth"], Exponent: r["exponent"]}
		near("ineichen", ClearSky(sun, Place{Altitude: r["altitude"]}, r["turbidity"], r["extra"]), r)
		near("solis", haze.ClearSkySolis(sun, r["pressure"], r["extra"]), r)
		near("bird", haze.ClearSkyBird(sun, r["pressure"], r["extra"], r["albedo"]), r)
		c.near("haurwitz", ClearSkyHaurwitz(sun), r["haurwitz"], 1e-9, r)
		c.near("turbidity from haze", haze.Turbidity(r["mass"]), r["linke"], 1e-10, r)
	}
}

func TestMonthlyTurbidityMatchesPvlib(t *testing.T) {
	c := compare(t)
	var months MonthlyTurbidity
	for i, r := range reference(t, "turbidity_months") {
		months[i] = r["turbidity"]
	}
	for _, r := range reference(t, "turbidity") {
		c.near("turbidity", months.At(r.time()), r["turbidity"], 1e-12, r)
	}
}

func TestDayMatchesPvlib(t *testing.T) {
	c := compare(t)
	seconds := func(t time.Time) float64 { return float64(t.UnixNano()) / 1e9 }
	dark, bright, compared := 0, 0, 0
	for _, r := range reference(t, "sunrise") {
		place := Place{Latitude: r["latitude"], Longitude: r["longitude"], Altitude: 1000}
		day := DayAt(r.time().UTC(), place)
		c.near("noon in seconds", seconds(day.Noon), r["noon"], 0.5, r)
		if day.Length == 0 || day.Length == 24*time.Hour {
			if !day.Sunrise.IsZero() || !day.Sunset.IsZero() {
				t.Errorf("%+v", day)
			}
			if day.Length == 0 {
				dark++
			} else {
				bright++
			}
		}
		if math.IsNaN(r["sunrise"]) != day.Sunrise.IsZero() {
			// The two may differ only on the day on which the sun just touches the horizon.
			touches := math.Inf(1)
			for _, hours := range []time.Duration{-12, 0, 12} {
				touches = math.Min(touches, math.Abs(SunAt(day.Noon.Add(hours*time.Hour), place, Air{}).Elevation+0.8333))
			}
			if touches > 0.5 {
				t.Errorf("%+v, and pvlib gives a sunrise at %g for %v", day, r["sunrise"], r)
			}
			continue
		}
		if day.Sunrise.IsZero() {
			continue
		}
		// pvlib takes one step from an estimate. That is rough where the sun rises at a
		// small angle, so the elevation of the sun is the better check there.
		for name, at := range map[string]time.Time{"sunrise": day.Sunrise, "sunset": day.Sunset} {
			c.near("elevation at "+name, SunAt(at, Place{Latitude: r["latitude"], Longitude: r["longitude"]}, Air{}).Elevation, -0.8333, 1e-5, r)
			// On another date in universal time, pvlib takes the sun of a day too early or late.
			if sameDate := at.UTC().YearDay() == r.time().UTC().YearDay(); sameDate && math.Abs(r["latitude"]) < 60 {
				c.near(name+" in seconds, up to 60 degrees", seconds(at), r[name], 3, r)
				compared++
			}
		}
		if !day.Sunrise.Before(day.Noon) || !day.Noon.Before(day.Sunset) || day.Length != day.Sunset.Sub(day.Sunrise) {
			t.Errorf("wrong order: %+v", day)
		}
	}
	if dark < 20 || bright < 20 || compared < 500 {
		t.Errorf("only %d days without sun, %d without night and %d compared", dark, bright, compared)
	}
}

func TestDayUsesTheTimeZone(t *testing.T) {
	auckland := time.FixedZone("NZDT", 13*3600)
	place := Place{Latitude: -36.85, Longitude: 174.76}
	for _, hour := range []int{0, 1, 12, 23} {
		day := DayAt(time.Date(2027, 1, 20, hour, 30, 0, 0, auckland), place)
		for _, at := range []time.Time{day.Sunrise, day.Noon, day.Sunset} {
			if y, m, d := at.Date(); y != 2027 || m != 1 || d != 20 || at.Location() != auckland {
				t.Errorf("at %d:30: %v", hour, at)
			}
		}
	}
}

func TestSplitModelsMatchPvlib(t *testing.T) {
	c := compare(t)
	models := map[string]SplitModel{"erbs_driesse": ErbsDriesse, "orgill_hollands": OrgillHollands, "boland": Boland, "louche": Louche}
	for _, r := range reference(t, "splits") {
		for name, model := range models {
			light := model.Split(r["ghi"], r["zenith"], r["extra"])
			c.near(name+", direct", light.Direct, r[name+"_dni"], 1e-8, r)
			c.near(name+", diffuse", light.Diffuse, r[name+"_dhi"], 1e-8, r)
		}
		light := SplitDISC(GlobalLight{Time: r.time(), Global: r["ghi"], Zenith: r["zenith"]}, 93000)
		c.near("DISC", light.Direct, r["disc_dni"], 1e-8, r)
	}
	if !math.IsNaN(SplitModel(99).Split(100, 50, 1360).Direct) || SplitModel(99).String() != "SplitModel(99)" || Louche.String() != "Louche" {
		t.Error("an unknown model has a result, or a wrong name")
	}
}

func TestSplitSeriesMatchesPvlib(t *testing.T) {
	c := compare(t)
	rows := reference(t, "series")
	plain, water := make([]GlobalLight, len(rows)), make([]GlobalLight, len(rows))
	for i, r := range rows {
		plain[i] = GlobalLight{Time: r.time(), Global: r["ghi"], Zenith: r["zenith"]}
		water[i] = plain[i]
		water[i].Water = WaterFromDewPoint(r["dew"])
	}
	without, with := SplitSeries(plain, 99000), SplitSeries(water, 99000)
	for i, r := range rows {
		c.near("direct", without[i].Direct, r["dni"], 1e-8, r)
		c.near("direct, with water", with[i].Direct, r["dni_dew"], 1e-8, r)
		c.near("direct, one moment alone", SplitSeries(plain[i:i+1], 99000)[0].Direct, r["dni_alone"], 1e-8, r)
		for _, light := range []Sunlight{without[i], with[i]} {
			c.near("all light", light.Diffuse+light.Direct*math.Max(cosd(r["zenith"]), 0), r["ghi"], 1e-9, r)
		}
	}
	if none := SplitSeries(nil, 99000); len(none) != 0 {
		t.Errorf("no moments: %+v", none)
	}
}

func TestPerezDriesseMatchesPvlib(t *testing.T) {
	c := compare(t)
	for _, r := range reference(t, "smooth") {
		sun := SunPosition{ApparentZenith: r["zenith"], Azimuth: r["sun_azimuth"]}
		sky := Panel{r["tilt"], r["azimuth"]}.SkyLight(sun, Sunlight{Direct: r["dni"], Diffuse: r["dhi"]}, r["extra"], PerezDriesse)
		c.near("sky", sky.Total, r["total"], 1e-8, r)
		c.near("even", sky.Even, r["even"], 1e-8, r)
		c.near("around the sun", sky.AroundSun, r["around"], 1e-8, r)
		c.near("horizon", sky.Horizon, r["horizon"], 1e-8, r)
	}
}

func TestLightFromPanelMatchesPvlib(t *testing.T) {
	c := compare(t)
	for _, r := range reference(t, "sensor") {
		sun, panel := SunPosition{ApparentZenith: r["zenith"], Azimuth: r["sun_azimuth"]}, Panel{r["tilt"], r["azimuth"]}
		light, found := LightFromPanel(r["measured"], panel, sun, r["extra"], r["albedo"])
		if !found {
			t.Fatalf("no light for %v", r)
		}
		c.near("global", light.Global, r["found"], 1e-4, r) // pvlib stops after 25 halves
		back := panel.Irradiance(sun, light, r["extra"], r["albedo"], PerezDriesse).Total()
		c.near("back on the panel", back, r["measured"], 1e-4, r)
	}
	low := SunPosition{ApparentZenith: 95, Azimuth: 180}
	if light, found := LightFromPanel(500, Panel{30, 180}, low, 1360, 0.2); found {
		t.Errorf("500 W/m² without sun: %+v", light)
	}
	if light, found := LightFromPanel(0, Panel{30, 180}, low, 1360, 0.2); !found || light != (Sunlight{}) {
		t.Errorf("no light: %+v, %v", light, found)
	}
}
