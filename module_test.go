package solarpv

import (
	"math"
	"os"
	"strings"
	"testing"
)

func listedModules(t testing.TB) []ListedModule {
	t.Helper()
	file, err := os.Open("testdata/modules.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	modules, err := ReadCECModules(file)
	if err != nil || len(modules) != 300 {
		t.Fatalf("%d modules, %v", len(modules), err)
	}
	return modules
}

func TestCurveMatchesPvlib(t *testing.T) {
	c := compare(t)
	modules := listedModules(t)
	pan := PVsystModule{Light: 13.9, Saturation: 2.5e-11, Series: 0.2, Shunt: 350, ShuntDark: 1400, ShuntExponent: 5.5,
		Ideality: 1.05, IdealityChange: -0.0004, Cells: 66, LightChange: 0.0045, Gap: 1.121}
	for _, r := range reference(t, "curve") {
		var module ModuleModel = pan
		if r["module"] >= 0 {
			module = modules[int(r["module"])].Module
		}
		if err := module.Validate(); err != nil {
			t.Fatal(err)
		}
		d := module.At(r["light"], r["cell"])
		c.near("light current", d.Light, r["IL"], 1e-9, r)
		c.near("saturation current, relative", d.Saturation/r["I0"], 1, 1e-8, r)
		c.near("shunt resistance, relative", d.Shunt/r["Rsh"], 1, 1e-12, r)
		c.near("thermal voltage", d.Thermal, r["nNsVth"], 1e-9, r)

		// From here on with pvlib's own circuit, to look at the solver alone.
		d = Diode{r["IL"], r["I0"], r["Rs"], r["Rsh"], r["nNsVth"]}
		peak := d.MaxPower()
		c.near("short circuit current", d.ShortCircuit(), r["isc"], 1e-9, r)
		c.near("open circuit voltage", d.OpenCircuit(), r["voc"], 1e-9, r)
		c.near("maximum power", peak.Power(), r["pmp"], 1e-9, r)
		c.near("voltage at maximum power", peak.Voltage, r["vmp"], 1e-4, r) // the curve is flat there
		c.near("current at maximum power", peak.Current, r["imp"], 1e-4, r)
		c.near("current at a voltage", d.CurrentAt(r["voltage"]), r["current_there"], 1e-9, r)
		c.near("voltage at a current", d.VoltageAt(r["current"]), r["voltage_there"], 1e-8, r)

		// Independent of pvlib: no point near the maximum gives more.
		for _, step := range []float64{-0.01, -0.0001, 0.0001, 0.01} {
			if v := peak.Voltage * (1 + step); v*d.CurrentAt(v) > peak.Power()*(1+1e-12) {
				t.Fatalf("more power at %g V than at %g V, for %v", v, peak.Voltage, r)
			}
		}
	}
}

func TestDarkModule(t *testing.T) {
	for _, light := range []float64{0, -5} {
		d := listedModules(t)[0].Module.At(light, -10)
		if d.MaxPower() != (Point{}) || d.OpenCircuit() != 0 || d.ShortCircuit() != 0 || d.CurrentAt(20) != 0 {
			t.Errorf("light %g gives power", light)
		}
	}
	d := listedModules(t)[0].Module.At(1e-6, 25)
	if p := d.MaxPower(); !(p.Power() >= 0 && p.Power() < 1e-3) || d.OpenCircuit() < p.Voltage {
		t.Errorf("a trace of light gives %+v, open circuit %g", p, d.OpenCircuit())
	}
}

func TestFitMatchesDatasheet(t *testing.T) {
	c := compare(t)
	fits := reference(t, "fit")
	both, only, none := 0, 0, 0
	for i, listed := range listedModules(t) {
		sheet, r := listed.Datasheet, fits[i]
		m, err := FitDatasheet(sheet)
		if err != nil {
			none++
			if !math.IsNaN(r["IL"]) {
				t.Errorf("%s: %v, but pvlib finds %v", listed.Name, err, r)
			}
			continue
		}
		// Independent of pvlib: the module gives the values of its data sheet.
		d := m.At(1000, 25)
		c.near("short circuit current", d.ShortCircuit(), sheet.ShortCircuit, 1e-6, r)
		c.near("open circuit voltage", d.OpenCircuit(), sheet.OpenCircuit, 1e-6, r)
		c.near("maximum power", d.MaxPower().Power(), sheet.MaxPower.Power(), 1e-5, r)
		c.near("voltage at maximum power", d.MaxPower().Voltage, sheet.MaxPower.Voltage, 1e-5, r)
		c.near("open circuit voltage, 2 °C warmer", m.At(1000, 27).OpenCircuit(), sheet.OpenCircuit*(1+2*sheet.VoltageChange), 1e-6, r)
		if math.IsNaN(r["IL"]) {
			only++ // the checks above have shown that it is right
			continue
		}
		both++
		c.near("light current", m.Light, r["IL"], 1e-5, r)
		c.near("series resistance", m.Series, r["Rs"], 1e-5, r)
		c.near("thermal voltage", m.Thermal, r["a"], 1e-5, r)
		c.near("leak through the shunt, 1/Ω", 1/m.Shunt, 1/r["Rsh"], 1e-6, r)
	}
	t.Logf("%d fitted by both, %d only here, %d by neither", both, only, none)
	if both < 200 {
		t.Errorf("only %d modules to compare", both)
	}
}

func TestFitRefusesWrongDatasheet(t *testing.T) {
	good := Datasheet{Point{44.8, 13.62}, 53.4, 14.31, 0.00046, -0.0025}
	if _, err := FitDatasheet(good); err != nil {
		t.Fatal(err)
	}
	for want, change := range map[string]func(*Datasheet){
		"change of the voltage": func(s *Datasheet) { s.VoltageChange = -0.25 }, // percent
		"change of the current": func(s *Datasheet) { s.CurrentChange = 0.046 }, // percent
		"current at maximum":    func(s *Datasheet) { s.MaxPower.Current = 15 },
		"no single diode":       func(s *Datasheet) { s.MaxPower = Point{52, 14.2} },
		"open circuit voltage":  func(s *Datasheet) { s.OpenCircuit = math.NaN() },
	} {
		sheet := good
		change(&sheet)
		if m, err := FitDatasheet(sheet); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: module %+v, error %v", want, m, err)
		}
	}
}

func TestReadCECModulesRefusesWrongList(t *testing.T) {
	text, err := os.ReadFile("testdata/modules.csv")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitN(string(text), "\n", 6)[:5]
	list := strings.Join(lines, "\n")
	if m, err := ReadCECModules(strings.NewReader(list)); err != nil || len(m) != 2 {
		t.Fatalf("%d modules, %v", len(m), err)
	}
	for want, wrong := range map[string]string{
		"EOF":             "",
		`no column "A_c"`: strings.Replace(list, "A_c", "area", 1),
		"line 5: a_ref":   strings.Join(append(lines[:4:4], strings.Replace(lines[4], ","+strings.Split(lines[4], ",")[16]+",", ",x,", 1)), "\n"),
		"wrong number of": list + "\nshort,line",
	} {
		if _, err := ReadCECModules(strings.NewReader(wrong)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}

func roof(t testing.TB) System {
	return System{Place: Place{52.23, 21.01, 110}, Albedo: 0.2, Sky: Perez, Inverter: PVWattsInverter(9000),
		Arrays: []Array{{Mount: Panel{30, 200}, Source: Strings{Module: listedModules(t)[0].Module, Series: 18, Parallel: 2},
			Cover: PlainGlass(), Heating: CloseRoofGlassGlass()}}}
}

func TestStringsMatchModelChain(t *testing.T) {
	c := compare(t)
	system := roof(t)
	rows := reference(t, "strings")
	weather := make([]Weather, len(rows))
	for i, r := range rows {
		weather[i] = Weather{Time: r.time(), Light: Sunlight{r["ghi"], r["dni"], r["dhi"]}, Air: r["temp_air"], Wind: r["wind_speed"]}
	}
	outputs, err := system.Run(weather)
	if err != nil {
		t.Fatal(err)
	}
	for i, out := range outputs {
		at := system.Arrays[0].Source.(Strings).Operate(out.Arrays[0].CellIrradiance, out.Arrays[0].CellTemperature)
		c.near("voltage", at.Voltage, rows[i]["v_mp"], 1e-2, rows[i]) // the curve is flat there
		c.near("current", at.Current, rows[i]["i_mp"], 1e-3, rows[i])
		c.near("DC", out.DC, rows[i]["p_mp"], 1e-5, rows[i])
		c.near("AC", out.AC, rows[i]["ac"], 1e-5, rows[i])
	}
}

func TestInputLimits(t *testing.T) {
	module := listedModules(t)[0].Module
	free := Strings{Module: module, Series: 10, Parallel: 3}
	best := free.Operate(800, 40)
	open, short := module.At(800, 40).OpenCircuit()*10, module.At(800, 40).ShortCircuit()*3
	for name, c := range map[string]struct {
		input Input
		want  func(Point) bool
	}{
		"inside the range":     {Input{TrackLow: best.Voltage * 0.9, TrackHigh: best.Voltage * 1.1, MaxCurrent: short}, func(p Point) bool { return p == best }},
		"below the range":      {Input{TrackLow: best.Voltage * 1.05}, func(p Point) bool { return math.Abs(p.Voltage-best.Voltage*1.05) < 1e-9 && p.Current < best.Current }},
		"above the range":      {Input{TrackHigh: best.Voltage * 0.8}, func(p Point) bool { return math.Abs(p.Voltage-best.Voltage*0.8) < 1e-9 && p.Current > best.Current }},
		"open circuit too low": {Input{TrackLow: open * 1.01}, func(p Point) bool { return p == Point{} }},
		"more current than it can": {Input{MaxCurrent: best.Current / 2}, func(p Point) bool {
			return math.Abs(p.Current-best.Current/2) < 1e-9 && p.Voltage > best.Voltage && p.Voltage < open
		}},
	} {
		limited := free
		limited.Input = c.input
		if err := limited.Validate(); err != nil {
			t.Fatal(err)
		}
		if p := limited.Operate(800, 40); !c.want(p) || p.Power() > best.Power() {
			t.Errorf("%s: %+v, without limits %+v", name, p, best)
		}
	}
}

func TestSeriesRange(t *testing.T) {
	module := listedModules(t)[0].Module
	input := Input{MaxVoltage: 1000, TrackLow: 350, TrackHigh: 800}
	fewest, most, err := input.SeriesRange(module, -20, 70)
	if err != nil {
		t.Fatal(err)
	}
	cold, hot := module.At(1000, -20).OpenCircuit(), module.At(1000, 70).MaxPower().Voltage
	if float64(most)*cold > 1000 || float64(most+1)*cold <= 1000 || float64(fewest)*hot < 350 || float64(fewest-1)*hot >= 350 {
		t.Errorf("%d to %d modules, with %.1f V cold and %.1f V hot", fewest, most, cold, hot)
	}
	if _, _, err := (Input{TrackLow: 350}).SeriesRange(module, -20, 70); err == nil {
		t.Error("no highest voltage, and no error")
	}
	if _, _, err := input.SeriesRange(module, 70, -20); err == nil {
		t.Error("cold and hot are mixed up, and no error")
	}
}

func TestStringsRefuseWrongValues(t *testing.T) {
	good := Strings{Module: listedModules(t)[0].Module, Series: 10, Parallel: 1}
	for want, change := range map[string]func(*Strings){
		"no module":              func(s *Strings) { s.Module = nil },
		"modules in series":      func(s *Strings) { s.Series = 0 },
		"strings in parallel":    func(s *Strings) { s.Parallel = -1 },
		"saturation current":     func(s *Strings) { s.Module = CECModule{} },
		"shunt exponent":         func(s *Strings) { s.Module = PVsystModule{} },
		"is above the highest":   func(s *Strings) { s.Input = Input{TrackLow: 800, TrackHigh: 300} },
		"highest current of the": func(s *Strings) { s.Input.MaxCurrent = math.NaN() },
	} {
		wrong := good
		change(&wrong)
		system := roof(t)
		system.Arrays[0].Source = wrong
		if _, err := system.Run(nil); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "array 0") {
			t.Errorf("%s: %v", want, err)
		}
	}
}
