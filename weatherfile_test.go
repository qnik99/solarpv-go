package solarpv

import (
	"io"
	"math"
	"os"
	"strings"
	"testing"
	"time"
)

func openWeather(t *testing.T, name string, read func(io.Reader) (WeatherFile, error)) WeatherFile {
	t.Helper()
	from, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer from.Close()
	file, err := read(from)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(file.Weather); n != 96 || len(file.Rain) != n || len(file.SnowDepth) != n {
		t.Fatalf("%s: %d moments, %d with rain, %d with snow", name, n, len(file.Rain), len(file.SnowDepth))
	}
	return file
}

func TestWeatherFilesMatchPvlib(t *testing.T) {
	c := compare(t)
	for _, test := range []struct {
		name  string
		read  func(io.Reader) (WeatherFile, error)
		later time.Duration // than the time that pvlib gives
		water float64       // cm for 1 in the file
		place Place
	}{
		{"typical.tmy3", ReadTMY3, -30 * time.Minute, 1, Place{36.1, -79.95, 273}},
		{"cold.tmy3", ReadTMY3, -30 * time.Minute, 1, Place{55.317, -160.517, 7}},
		{"typical.pvgis", ReadPVGIS, 634 * time.Second, 0.1, Place{45, 8, 250}},
		// By the header, this file would be an hour earlier.
		{"typical.epw", ReadEPW, time.Hour + 634*time.Second, 0.1, Place{45, 8, 250}},
	} {
		file := openWeather(t, test.name, test.read)
		if file.Place != test.place {
			t.Errorf("%s: %+v", test.name, file.Place)
		}
		for i, r := range reference(t, strings.ReplaceAll(test.name, ".", "_")) {
			w := file.Weather[i]
			if want := r.time().Add(test.later); !w.Time.Equal(want) {
				t.Fatalf("%s, moment %d: %v, not %v", test.name, i, w.Time, want.UTC())
			}
			or := func(value, low, high, other float64) float64 {
				if value < low || value > high {
					return other
				}
				return value
			}
			c.near("global", w.Light.Global, r["ghi"], 0, r)
			c.near("direct", w.Light.Direct, r["dni"], 0, r)
			c.near("diffuse", w.Light.Diffuse, r["dhi"], 0, r)
			c.near("air", w.Air, r["air"], 0, r)
			c.near("wind", w.Wind, r["wind"], 0, r)
			c.near("infrared", w.Infrared, r["infrared"], 0, r)
			c.near("albedo", w.Albedo, or(r["albedo"], 0, 1, 0), 0, r)
			c.near("rain", file.Rain[i], or(r["rain"], 0, 900, 0), 0, r)
			want := or(r["water"], 0.01, 200, 0) * test.water
			if want == 0 {
				want = WaterFromHumidity(r["air"], r["humidity"])
			}
			c.near("water", w.Water, want, 1e-15, r)
		}
		// Every moment with light has the sun above the horizon, or close to it.
		for _, w := range file.Weather {
			// It can rise or set during the hour.
			highest := math.Max(SunAt(w.Time.Add(-30*time.Minute), file.Place, Air{}).Elevation, SunAt(w.Time.Add(30*time.Minute), file.Place, Air{}).Elevation)
			if w.Light.Direct > 20 && highest < 0 {
				t.Errorf("%s: %+v at %v with the sun at %g degrees", test.name, w.Light, w.Time, highest)
			}
		}
	}
}

func TestTheTwoFilesOfPVGISAgree(t *testing.T) {
	a, b := openWeather(t, "typical.pvgis", ReadPVGIS), openWeather(t, "typical.epw", ReadEPW)
	for i := range a.Weather {
		if !a.Weather[i].Time.Equal(b.Weather[i].Time) || a.Weather[i].Light != b.Weather[i].Light {
			t.Fatalf("%+v and %+v", a.Weather[i], b.Weather[i])
		}
	}
}

const epwHead = `LOCATION,Somewhere,-,XX,TEST,1,50.0,20.0,1.0,300
DATA PERIODS,1,%RECORDS%,Data,Sunday, 1/ 1,12/31
`

func TestEPWByHand(t *testing.T) {
	line := "2001,7,1,HOUR,MINUTE,?9,20.5,10,60,98000,0,1300,350,500,600,200,0,0,0,0,180,3.5,5,5,20,1000,9,999999999,25,0.1,12,88,0.3,1.5,1\n"
	at := func(hour, minute string) string {
		return strings.NewReplacer("HOUR", hour, "MINUTE", minute).Replace(line)
	}
	head := func(records string) string { return strings.Replace(epwHead, "%RECORDS%", records, 1) }
	zone := time.FixedZone("", 3600)
	for text, want := range map[string]time.Time{
		head("1") + at("13", "60"): time.Date(2001, 7, 1, 12, 30, 0, 0, zone),
		head("1") + at("13", "0"):  time.Date(2001, 7, 1, 12, 30, 0, 0, zone),
		head("4") + at("13", "15"): time.Date(2001, 7, 1, 12, 7, 30, 0, zone),
		head("4") + at("13", "60"): time.Date(2001, 7, 1, 12, 52, 30, 0, zone),
	} {
		file, err := ReadEPW(strings.NewReader(text))
		if err != nil {
			t.Fatal(err)
		}
		w := file.Weather[0]
		if !w.Time.Equal(want) || w.Albedo != 0.3 || w.Water != 2.5 || w.Infrared != 350 || file.Rain[0] != 1.5 || file.SnowDepth[0] != 12 || file.Name != "Somewhere" {
			t.Errorf("%+v, not at %v", file, want)
		}
	}
}

func TestInYear(t *testing.T) {
	file := openWeather(t, "typical.tmy3", ReadTMY3)
	zone := file.Weather[0].Time.Location()
	file.Weather[5].Time = time.Date(2004, 2, 29, 12, 30, 0, 0, zone)
	file.Rain[6] = 7
	same := file.InYear(2027)
	if len(same.Weather) != 95 || len(same.Rain) != 95 || len(same.SnowDepth) != 95 || same.Rain[5] != 7 || len(file.InYear(2028).Weather) != 96 {
		t.Errorf("%d moments, rain %v", len(same.Weather), same.Rain[5])
	}
	for i, w := range same.Weather {
		if w.Time.Year() != 2027 || i > 0 && !w.Time.After(same.Weather[i-1].Time) {
			t.Fatalf("moment %d at %v", i, w.Time)
		}
	}
	if file.Weather[0].Time.Year() == 2027 {
		t.Error("the file itself changed")
	}
}

func TestWeatherFilesRunASystem(t *testing.T) {
	file := openWeather(t, "typical.epw", ReadEPW).InYear(2027)
	system := roof(t)
	system.Place = file.Place
	system.Arrays[0].Spectrum = MonoSpectrum()
	system.Arrays[0].Heating = SkyHeating{FaimanHeating{25, 6.84}, 0.88, 1}
	outputs, err := system.Run(file.Weather)
	if err != nil {
		t.Fatal(err)
	}
	energy := 0.0
	for _, out := range outputs {
		energy += out.AC / 1000
	}
	if !(energy > 10 && energy < 500) || math.IsNaN(energy) {
		t.Errorf("%g kWh in four days", energy)
	}
}

func TestWeatherFilesSayWhatIsWrong(t *testing.T) {
	text := func(name string) string {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	tmy3, epw, pvgis := text("typical.tmy3"), text("typical.epw"), text("typical.pvgis")
	for want, test := range map[string]struct {
		read func(io.Reader) (WeatherFile, error)
		text string
	}{
		"TMY3 file: there is no weather in it":           {ReadTMY3, ""},
		"EPW file: there is no weather in it":            {ReadEPW, "hello\n"},
		"PVGIS file: there is no weather in it":          {ReadPVGIS, "hello\n"},
		`TMY3 file, line 2: there is no column "Pwat`:    {ReadTMY3, strings.Replace(tmy3, "Pwat (cm)", "Water", 1)},
		`PVGIS file, line 18: there is no column "IR(h)`: {ReadPVGIS, strings.Replace(pvgis, "IR(h),", "X,", 1)},
		"TMY3 file, line 3: no wind":                     {ReadTMY3, strings.Replace(tmy3, ",6.2,A,7,16100", ",-9900,A,7,16100", 1)},
		"EPW file, line 9: no air temperature":           {ReadEPW, strings.Replace(epw, ",2.04,", ",99.9,", 1)},
		"EPW file, line 9: strconv.ParseFloat":           {ReadEPW, strings.Replace(epw, ",2.04,", ",cold,", 1)},
		"EPW file, line 9: there is no column":           {ReadEPW, epw[:strings.Index(epw, ",2.04,")] + "\n"},
		"PVGIS file, line 19: no global irradiance":      {ReadPVGIS, strings.Replace(pvgis, ",94.38,0.0,", ",94.38,-9,", 1)},
	} {
		file, err := test.read(strings.NewReader(test.text))
		if err == nil || !strings.Contains(err.Error(), want) || len(file.Weather) != 0 {
			t.Errorf("%s: %v", want, err)
		}
	}
}
