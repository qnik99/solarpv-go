package solarpv

import (
	"io"
	"math"
	"os"
	"strings"
	"testing"
)

func list[T any](t testing.TB, name string, read func(io.Reader) ([]T, error), count int) []T {
	t.Helper()
	file, err := os.Open("testdata/" + name + ".csv")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	items, err := read(file)
	if err != nil || len(items) != count {
		t.Fatalf("%s: %d items, %v", name, len(items), err)
	}
	return items
}

func TestSandiaInverterMatchesPvlib(t *testing.T) {
	c := compare(t)
	inverters := list(t, "inverters", ReadCECInverters, 100)
	for _, listed := range inverters {
		if err := listed.Inverter.Validate(); err != nil {
			t.Errorf("%s: %v", listed.Name, err)
		}
		if err := listed.Input.Validate(); err != nil || listed.Input.MaxVoltage < listed.Input.TrackHigh || listed.Input.TrackLow >= listed.Input.TrackHigh {
			t.Errorf("%s: %+v, %v", listed.Name, listed.Input, err)
		}
	}
	for _, r := range reference(t, "sandia_inverter") {
		inverter := inverters[int(r["inverter"])].Inverter
		c.near("AC, one array", inverter.AC([]DC{{r["power"], r["first"]}}), r["one"], 1e-7*inverter.ACLimit, r)
		two := []DC{{r["part"], r["first"]}, {r["power"] - r["part"], r["second"]}}
		c.near("AC, two arrays", inverter.AC(two), r["two"], 1e-7*inverter.ACLimit, r)
	}
}

func TestSandiaModuleMatchesPvlib(t *testing.T) {
	c := compare(t)
	modules := list(t, "sandia_modules", ReadSandiaModules, 80)
	for _, r := range reference(t, "sandia_module") {
		m := modules[int(r["module"])]
		m.Module.OpenCircuitDim, m.Module.VoltageDim = r["open_dim"], r["dim"]
		if err := (SandiaStrings{m.Module, 1, 1}).Validate(); err != nil {
			t.Fatalf("%s: %v", m.Name, err)
		}
		points := m.Module.At(r["light"], r["cell"])
		if r["light"] == 0 { // pvlib has numbers for some of them only
			if points != (SandiaPoints{}) {
				t.Errorf("%s in the dark: %+v", m.Name, points)
			}
			continue
		}
		c.near("short circuit current", points.ShortCircuit, r["isc"], 1e-9, r)
		c.near("open circuit voltage", points.OpenCircuit, r["voc"], 1e-7, r)
		c.near("voltage at maximum power", points.MaxPower.Voltage, r["vmp"], 1e-7, r)
		c.near("current at maximum power", points.MaxPower.Current, r["imp"], 1e-9, r)
		array := SandiaStrings{m.Module, 3, 2}.DC(r["light"], r["cell"])
		c.near("power of strings", array.Power, 6*r["pmp"], 1e-6, r)
		c.near("voltage of strings", array.Voltage, 3*r["vmp"], 1e-6, r)
		c.near("spectrum", m.Spectrum.Factor(r["mass"], 0), r["spectrum"], 1e-9, r)
		c.near("cover", m.Cover.Transmits(r["aoi"]), r["cover"], 1e-9, r)
		c.near("heating", m.Heating.CellTemperature(r["light"], 20, 3), r["warmth"], 1e-9, r)
	}
}

func sandiaRoofs(t testing.TB) System {
	r := reference(t, "sandia_system")[0]
	m := list(t, "sandia_modules", ReadSandiaModules, 80)[5]
	array := func(azimuth float64, parallel int) Array {
		return Array{Mount: Panel{20, azimuth}, Source: SandiaStrings{m.Module, int(r["series"]), parallel}, Cover: m.Cover, Heating: m.Heating, Spectrum: m.Spectrum}
	}
	return System{Place: Place{35.05, -106.54, 1660}, Albedo: 0.2, Sky: HayDavies, Arrays: []Array{array(135, 2), array(225, 1)},
		Inverter: list(t, "inverters", ReadCECInverters, 100)[int(r["inverter"])].Inverter}
}

func TestSandiaSystemMatchesModelChain(t *testing.T) {
	c := compare(t)
	system := sandiaRoofs(t)
	rows := reference(t, "sandia_system")
	weather := make([]Weather, len(rows))
	for i, r := range rows {
		weather[i] = Weather{Time: r.time(), Light: Sunlight{r["ghi"], r["dni"], r["dhi"]}, Air: r["temp_air"], Wind: r["wind_speed"]}
	}
	outputs, err := system.Run(weather)
	if err != nil {
		t.Fatal(err)
	}
	light := 0
	for i, out := range outputs {
		if math.IsNaN(rows[i]["ac"]) { // pvlib gives no number at night
			if out.DC != 0 || out.AC != -system.Inverter.(SandiaInverter).Night || out.AC >= 0 {
				t.Errorf("at night: %+v", out)
			}
			continue
		}
		light++
		c.near("power of the first array", out.Arrays[0].DC, rows[i]["first_power"], 1e-6, rows[i])
		c.near("voltage of the first array", out.Arrays[0].Voltage, rows[i]["first_voltage"], 1e-6, rows[i])
		c.near("power of the second array", out.Arrays[1].DC, rows[i]["second_power"], 1e-6, rows[i])
		c.near("AC", out.AC, rows[i]["ac"], 1e-6, rows[i])
	}
	if light < 100 {
		t.Errorf("only %d moments with light", light)
	}
}

func TestCoversMatchPvlib(t *testing.T) {
	c := compare(t)
	measured := MeasuredCover{{0, 1}, {30, 0.99}, {60, 0.93}, {75, 0.72}}
	for _, r := range reference(t, "covers") {
		c.near("Schlick", SchlickCover{}.Transmits(r["aoi"]), r["schlick"], 1e-12, r)
		c.near("measured", measured.Transmits(r["aoi"]), r["measured"], 1e-12, r)
	}
	glass, simple := WithDiffuse(PlainGlass()), WithDiffuse(ASHRAECover(0.05))
	for _, r := range reference(t, "diffuse") {
		tolerance := 1e-9
		if math.Mod(r["tilt"], 5) != 0 {
			tolerance = 0.0005 // between two steps of the table
		}
		seen := (1 + cosd(r["tilt"])) / 2 // nearly nothing of the sky for a panel that looks down
		for name, cover := range map[string]DiffuseCover{"glass": glass, "ashrae": simple} {
			sky, ground := cover.TransmitsDiffuse(r["tilt"])
			c.near(name+", sky", sky*seen, r[name+"_sky"]*seen, tolerance, r)
			c.near(name+", ground", ground*(1-seen), r[name+"_ground"]*(1-seen), tolerance, r)
		}
	}
}

func TestSpectrumMatchesPvlib(t *testing.T) {
	c := compare(t)
	kinds := map[string]WaterSpectrum{"cdte": CdTeSpectrum(), "monosi": MonoSpectrum(), "polysi": PolySpectrum(), "cigs": CIGSSpectrum(), "asi": AmorphousSpectrum()}
	for _, r := range reference(t, "spectrum") {
		for name, spectrum := range kinds {
			c.near(name, spectrum.Factor(r["mass"], r["water"]), r[name], 1e-12, r)
		}
		c.near("water from the humidity", WaterFromHumidity(r["air"], r["humidity"]), r["from_humidity"], 1e-12, r)
	}
}

func TestDiffuseCoverTakesLight(t *testing.T) {
	plain := roof(t)
	array := plain.Arrays[0]
	array.Cover = WithDiffuse(PlainGlass())
	both := plain
	both.Arrays = []Array{array}
	weather := madeUpWeather(300)
	without, err := plain.Run(weather)
	if err != nil {
		t.Fatal(err)
	}
	with, err := both.Run(weather)
	if err != nil {
		t.Fatal(err)
	}
	sky, ground := array.Cover.(DiffuseCover).TransmitsDiffuse(30)
	for i := range with {
		a, b := with[i].Arrays[0], without[i].Arrays[0]
		lost := a.Irradiance.Sky*(1-sky) + a.Irradiance.Ground*(1-ground)
		if a.Irradiance != b.Irradiance || math.Abs(b.CellIrradiance-a.CellIrradiance-lost) > 1e-9 {
			t.Fatalf("%+v with, %+v without", a, b)
		}
	}
}

func TestWaterReachesTheSpectrum(t *testing.T) {
	system := roof(t)
	system.Arrays[0].Spectrum = CdTeSpectrum()
	weather := madeUpWeather(100)
	if _, err := system.Run(weather); err == nil || !strings.Contains(err.Error(), "needs the water") {
		t.Errorf("no water, and error %v", err)
	}
	for i := range weather {
		weather[i].Water = 3
	}
	outputs, err := system.Run(weather)
	if err != nil {
		t.Fatal(err)
	}
	without, err := roof(t).Run(weather)
	if err != nil {
		t.Fatal(err)
	}
	for i, out := range outputs {
		mass := AbsoluteAirMass(AirMass(out.Sun.ApparentZenith), PressureAt(110))
		if want := without[i].Arrays[0].CellIrradiance * CdTeSpectrum().Factor(mass, 3); math.Abs(out.Arrays[0].CellIrradiance-want) > 1e-9 {
			t.Fatalf("%g W/m² on the cells, not %g", out.Arrays[0].CellIrradiance, want)
		}
	}
}

func TestSandiaRefusesWrongValues(t *testing.T) {
	for want, change := range map[string]func(*System){
		"knows the voltage":          func(s *System) { s.Arrays[1].Source = Rated{Power: 1000} },
		"AC limit":                   func(s *System) { s.Inverter = SandiaInverter{} },
		"ideality":                   func(s *System) { s.Arrays[0].Source = SandiaStrings{} },
		"at an air mass of 1.5 is 0": func(s *System) { s.Arrays[0].Spectrum = SandiaSpectrum{} },
		"and 1.42 cm of water is 0":  func(s *System) { s.Arrays[0].Spectrum = WaterSpectrum{} },
		"starts at an angle of 0":    func(s *System) { s.Arrays[0].Cover = MeasuredCover{{10, 1}} },
		"does not come after 40":     func(s *System) { s.Arrays[0].Cover = WithDiffuse(MeasuredCover{{0, 1}, {40, 1}, {40, 0.9}}) },
		"share that the cover":       func(s *System) { s.Arrays[0].Cover = MeasuredCover{{0, 100}} },
		"no column \"Vdcmax\"":       nil,
		"line 4: Pdco: strconv":      nil,
	} {
		var err error
		if change != nil {
			system := sandiaRoofs(t)
			change(&system)
			_, err = system.Run(nil)
		} else {
			text, _ := os.ReadFile("testdata/inverters.csv")
			lines := strings.Split(string(text), "\n")[:4]
			if strings.HasPrefix(want, "no column") {
				lines[0] = strings.Replace(lines[0], "Vdcmax", "Max", 1)
			} else {
				fields := strings.Split(lines[3], ",")
				fields[4] = "many"
				lines[3] = strings.Join(fields, ",")
			}
			_, err = ReadCECInverters(strings.NewReader(strings.Join(lines, "\n")))
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}
