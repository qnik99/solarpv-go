package solarpv

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
)

func text(t testing.TB, name string) string {
	t.Helper()
	content, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func readPAN(t testing.TB) ModuleFile {
	t.Helper()
	file, err := ReadPAN(strings.NewReader(text(t, "module.pan")))
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func readOND(t testing.TB) InverterFile {
	t.Helper()
	file, err := ReadOND(strings.NewReader(text(t, "inverter.ond")))
	if err != nil {
		t.Fatal(err)
	}
	return file
}

// pvsystRoof is a system with the module and the inverter of the two files.
func pvsystRoof(t testing.TB) System {
	module, inverter := readPAN(t), readOND(t)
	source := Strings{Module: module.Module, Series: 26, Parallel: 20, Input: inverter.Input(12)}
	return System{Place: Place{52.23, 21.01, 110}, Albedo: 0.2, Sky: Perez, Inverter: inverter.Inverter,
		Arrays: []Array{{Mount: Panel{30, 180}, Source: source, Cover: module.Cover, Heating: OpenRackGlassGlass(),
			Rows: Rows{Cover: 0.4}, Back: Back{Share: module.Bifacial}}}}
}

// pvlib repeats a name inside the level that it opens.
func TestComponentFilesMatchPvlib(t *testing.T) {
	for _, name := range []string{"module.pan", "inverter.ond"} {
		var want map[string]any
		if err := json.Unmarshal([]byte(text(t, strings.ReplaceAll(name, ".", "_")+".json")), &want); err != nil {
			t.Fatal(err)
		}
		all, err := readComponent(strings.NewReader(text(t, name)))
		if err != nil {
			t.Fatal(err)
		}
		values := 0
		var check func(got *component, above map[string]string, opener string, want map[string]any)
		check = func(got *component, above map[string]string, opener string, want map[string]any) {
			for key, value := range want {
				found, ok := got.values[key]
				if !ok && key == opener {
					found, ok = above[key], true
				}
				switch value := value.(type) {
				case map[string]any:
					if got.inside[key] == nil {
						t.Fatalf("%s: no level %q", name, key)
					}
					check(got.inside[key], got.values, key, value)
					continue
				case []any:
					var parts []string
					for _, part := range value {
						parts = append(parts, fmt.Sprint(part))
					}
					for i, part := range strings.Split(found, ",") {
						if number, err := strconv.ParseFloat(part, 64); err == nil {
							part = fmt.Sprint(number)
						}
						ok = ok && i < len(parts) && parts[i] == part
					}
				case float64:
					number, err := strconv.ParseFloat(found, 64)
					ok = err == nil && number == value
				case nil: // a line without a value
					ok = ok && found == ""
				default:
					ok = ok && found == fmt.Sprint(value)
				}
				if !ok {
					t.Errorf("%s: %s is %q, pvlib gives %v", name, key, found, value)
				}
				values++
			}
		}
		check(all, nil, "", want)
		if values < 60 {
			t.Errorf("%s: only %d values", name, values)
		}
	}
}

func TestPANMatchesPvlib(t *testing.T) {
	c := compare(t)
	module := readPAN(t).Module
	for _, r := range reference(t, "module_pan") {
		curve := module.At(r["irradiance"], r["cell"])
		c.near("power", curve.MaxPower().Power(), r["power"], 1e-6, r)
		c.near("short circuit", curve.ShortCircuit(), r["short"], 1e-9, r)
		c.near("open circuit", curve.OpenCircuit(), r["open"], 1e-7, r)
	}
}

func TestPANGivesItsDataSheet(t *testing.T) {
	f := readPAN(t)
	want := Datasheet{MaxPower: Point{Voltage: 41.96, Current: 13.11}, OpenCircuit: 49.9, ShortCircuit: 14, CurrentChange: 0.00728 / 14, VoltageChange: -0.128 / 49.9}
	if f.Name != "ET SOLAR ET-M772BH550GL" || f.Technology != "mtSiMono" || f.Width != 1.134 || f.Height != 2.278 || f.Groups != 3 ||
		f.MaxVoltage != 1500 || f.Bifacial != 0.7 || math.Abs(f.PowerChange+0.0034) > 1e-15 || fmt.Sprintf("%.12g", f.Datasheet) != fmt.Sprintf("%.12g", want) {
		t.Errorf("%+v", f)
	}
	if err := f.Datasheet.Validate(); err != nil {
		t.Error(err)
	}
	cover := f.Cover.(MeasuredCover)
	if len(cover) != 9 || cover[7] != (CoverPoint{Angle: 80, Transmits: 0.66}) {
		t.Errorf("cover: %v", cover)
	}
	curve := f.Module.At(1000, 25)
	if math.Abs(curve.ShortCircuit()-14) > 1e-9 || math.Abs(curve.OpenCircuit()-49.9) > 1e-9 || math.Abs(curve.MaxPower().Power()/550-1) > 0.002 {
		t.Errorf("%g A, %g V, %g W", curve.ShortCircuit(), curve.OpenCircuit(), curve.MaxPower().Power())
	}

	// The values of this file lose less power in the heat than its data sheet says.
	change := func(m PVsystModule) float64 {
		return (m.At(1000, 50).MaxPower().Power()/m.At(1000, 25).MaxPower().Power() - 1) / 25
	}
	if got := change(f.Module); math.Abs(got+0.002985) > 1e-6 {
		t.Errorf("the power changes by %g", got)
	}
	better, err := f.Module.WithPowerChange(f.PowerChange)
	if got := change(better); err != nil || math.Abs(got+0.0034) > 1e-9 {
		t.Errorf("the power changes by %g, %v", got, err)
	}
	if better.IdealityChange = f.Module.IdealityChange; better != f.Module {
		t.Errorf("other values changed: %+v", better)
	}
	if _, err := f.Module.WithPowerChange(-0.02); err == nil {
		t.Error("a module that loses 2% for each °C")
	}
	if _, err := (PVsystModule{}).WithPowerChange(-0.0034); err == nil {
		t.Error("an empty module")
	}
}

func TestONDMatchesItsCurves(t *testing.T) {
	c := compare(t)
	f := readOND(t)
	for _, r := range reference(t, "inverter_ond") {
		arrays := []DC{{r["total"] * r["share"], r["first"]}, {r["total"] * (1 - r["share"]), r["second"]}}
		c.near("AC", f.Inverter.ACAt(arrays, r["air"]), r["ac"], 1e-6, r)
	}
	if f.Name != "ChintPower CPS SCH275KTL-DO/US-800" || f.ACVoltage != 800 || f.Trackers != 12 || f.Inverter.Night != 5 || f.Inverter.Start != 500 {
		t.Errorf("%+v", f)
	}
	if got, want := f.Input(3), (Input{MaxVoltage: 1500, TrackLow: 500, TrackHigh: 1500, MaxCurrent: 90}); got != want {
		t.Errorf("%+v, not %+v", got, want)
	}

	// PVsyst wrote these efficiencies into the file.
	for i, want := range []struct{ voltage, highest, european float64 }{{880, 98.260, 97.986}, {1174, 99.040, 98.860}, {1300, 98.860, 98.661}} {
		efficiency := func(share float64) float64 { // at an AC power
			ac, low, high := share*250000, 0.0, 300000.0
			for range 60 {
				if middle := (low + high) / 2; f.Inverter.AC([]DC{{middle, want.voltage}}) < ac {
					low = middle
				} else {
					high = middle
				}
			}
			return 100 * ac / high
		}
		highest := 0.0
		for _, point := range f.Inverter.Curves[i].Points[1:] {
			highest = math.Max(highest, 100*point.AC/point.DC)
		}
		european := 0.03*efficiency(0.05) + 0.06*efficiency(0.1) + 0.13*efficiency(0.2) + 0.1*efficiency(0.3) + 0.48*efficiency(0.5) + 0.2*efficiency(1)
		if math.Abs(highest-want.highest) > 0.0006 || math.Abs(european-want.european) > 0.002 {
			t.Errorf("%g V: %.4f%% and %.4f%%, not %+v", want.voltage, highest, european, want)
		}
	}
}

func TestCurveInverter(t *testing.T) {
	f := readOND(t).Inverter
	for _, test := range []struct {
		name          string
		arrays        []DC
		air, from, to float64
	}{
		{"nothing", nil, 20, -5, -5},
		{"below the start", []DC{{499, 1000}}, 20, -5, -5},
		{"a missing power", []DC{{math.NaN(), 1000}}, 20, -5, -5},
		{"the last point goes on", []DC{{400000, 1174}}, 55, 157500, 157500},
		{"below the first voltage", []DC{{13012.7, 600}}, 20, 12500, 12500},
		{"above the last voltage", []DC{{12953.4, 1450}}, 20, 12500, 12500},
		{"an array without power has any voltage", []DC{{12850.8, 1174}, {0, 0}}, 20, 12500, 12500},
	} {
		if got := f.ACAt(test.arrays, test.air); !(got >= test.from-1e-6 && got <= test.to+1e-6) {
			t.Errorf("%s: %g", test.name, got)
		}
	}
	// AC has no temperature: it takes the first limit.
	if got := f.AC([]DC{{400000, 1174}}); got != 250000 {
		t.Errorf("AC without a temperature: %g", got)
	}
	// Two and five voltages.
	line := func(voltage, share float64) InverterCurve {
		return InverterCurve{voltage, []InverterPoint{{0, 0}, {1000, 1000 * share}}}
	}
	free := []PowerLimit{{0, 1e6}}
	two := CurveInverter{Curves: []InverterCurve{line(400, 0.9), line(600, 0.98)}, Limits: free}
	if got := two.AC([]DC{{500, 550}}); math.Abs(got-480) > 1e-9 {
		t.Errorf("two voltages: %g", got)
	}
	parabola := func(v float64) float64 { return 0.98 - math.Pow((v-650)/1000, 2) }
	five := CurveInverter{Limits: free}
	for _, v := range []float64{300, 400, 600, 800, 900} {
		five.Curves = append(five.Curves, line(v, parabola(v)))
	}
	for v := 300.0; v <= 900; v += 7 {
		if got := five.AC([]DC{{1000, v}}); math.Abs(got-1000*parabola(v)) > 1e-9 {
			t.Errorf("five voltages at %g V: %g, not %g", v, got, 1000*parabola(v))
		}
	}
	for name, change := range map[string]func(*CurveInverter){
		"no curve":         func(i *CurveInverter) { i.Curves = nil },
		"no limit":         func(i *CurveInverter) { i.Limits = nil },
		"start":            func(i *CurveInverter) { i.Start = -1 },
		"night":            func(i *CurveInverter) { i.Night = math.NaN() },
		"same voltage":     func(i *CurveInverter) { i.Curves = []InverterCurve{line(400, 0.9), line(400, 0.95)} },
		"more than it got": func(i *CurveInverter) { i.Curves = []InverterCurve{line(400, 1.01)} },
		"one point":        func(i *CurveInverter) { i.Curves = []InverterCurve{{400, []InverterPoint{{0, 0}}}} },
		"first point":      func(i *CurveInverter) { i.Curves = []InverterCurve{{400, []InverterPoint{{10, 5}, {20, 15}}}} },
		"falling": func(i *CurveInverter) {
			i.Curves = []InverterCurve{{400, []InverterPoint{{0, 0}, {20, 15}, {30, 14}}}}
		},
		"same power":   func(i *CurveInverter) { i.Curves = []InverterCurve{{400, []InverterPoint{{0, 0}, {20, 15}, {20, 16}}}} },
		"limit":        func(i *CurveInverter) { i.Limits = []PowerLimit{{40, -1}} },
		"limits order": func(i *CurveInverter) { i.Limits = []PowerLimit{{40, 10}, {40, 5}} },
	} {
		wrong := two
		change(&wrong)
		if wrong.Validate() == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if err := errorsOf(two, five, f); err != nil {
		t.Error(err)
	}
}

func errorsOf(inverters ...CurveInverter) error {
	for _, inverter := range inverters {
		if err := inverter.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// edited makes one change for each pair, and every old text has to be there.
func edited(t *testing.T, name string, pairs ...string) string {
	t.Helper()
	content := text(t, name)
	for i := 0; i < len(pairs); i += 2 {
		if !strings.Contains(content, pairs[i]) {
			t.Fatalf("no %q in %s", pairs[i], name)
		}
		content = strings.Replace(content, pairs[i], pairs[i+1], 1)
	}
	return content
}

func TestReadPANVariants(t *testing.T) {
	want := readPAN(t)
	read := func(pairs ...string) (ModuleFile, error) {
		return ReadPAN(strings.NewReader(edited(t, "module.pan", pairs...)))
	}
	windows := "\ufeff" + strings.ReplaceAll(text(t, "module.pan"), "\n", "\r\n")
	if got, err := ReadPAN(strings.NewReader(windows)); err != nil || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("a file of Windows: %v, %+v", err, got)
	}
	if got, err := read("Manufacturer=ET SOLAR", "Manufacturer=S\xfcd"); err != nil || got.Name != "Süd ET-M772BH550GL" {
		t.Errorf("one byte for each letter: %v, %q", err, got.Name)
	}
	if got, err := read("  Rp_0=2000\n", "", "  Rp_Exp=5.50\n", "", "  muGamma=-0.0001\n", "", "  BifacialityFactor=0.700\n", ""); err != nil ||
		got.Module.ShuntDark != 1200 || got.Module.ShuntExponent != 5.5 || got.Module.IdealityChange != 0 || got.Bifacial != 0 {
		t.Errorf("without the values that can be missing: %v, %+v", err, got)
	}
	for technology, gap := range map[string]float64{"mtSiPoly": 1.12, "mtHIT": 1.12, "mtCIS": 1.03, "mtCdTe": 1.5} {
		if got, err := read("mtSiMono", technology); err != nil || got.Module.Gap != gap {
			t.Errorf("%s: %v, %g eV", technology, err, got.Module.Gap)
		}
	}
	coated := Glass{Refraction: 1.526, Extinction: 4, Thickness: 0.002, Coating: 1.29}
	for front, cover := range map[string]Cover{"  FrontSurface=fsARCoating\n": coated, "  FrontSurface=fsNormalGlass\n": PlainGlass(), "": ASHRAECover(0.05)} {
		if got, err := read("  FrontSurface=fsARCoating\n", front, "IAMMode=UserProfile", "IAMMode=Default"); err != nil || got.Cover != cover {
			t.Errorf("%q: %v, %+v", front, err, got.Cover)
		}
	}
	for part, pairs := range map[string][]string{
		"no Isc":                   {"  Isc=14.000\n", ""},
		"no NCelS":                 {"  NCelS=72\n", ""},
		`Gamma is "much"`:          {"Gamma=0.980", "Gamma=much"},
		`technology "mtaSiH"`:      {"mtSiMono", "mtaSiH"},
		"D2MuTau":                  {"  Gamma=", "  D2MuTau=1.4\n  Gamma="},
		"1000 W/m² and 25 °C":      {"GRef=1000", "GRef=800"},
		"PVObject_=pvModule":       {"PVObject_=pvModule", "PVObject_=pvGInverter"},
		"data sheet 600.0 W":       {"Imp=13.110", "Imp=14.300"},
		"point 3 of a profile":     {"Point_3=30.0,1.00000", "Point_3=30.0"},
		"does not come after 30":   {"Point_4=40.0", "Point_4=25.0"},
		`"40.0;0.99000" and not a`: {"Point_4=40.0,0.99000", "Point_4=40.0;0.99000"},
	} {
		if _, err := read(pairs...); err == nil || !strings.HasPrefix(err.Error(), "PAN file: ") || !strings.Contains(err.Error(), part) {
			t.Errorf("%s: %v", part, err)
		}
	}
	if _, err := ReadPAN(strings.NewReader("")); err == nil {
		t.Error("an empty file")
	}
}

func TestReadONDVariants(t *testing.T) {
	read := func(pairs ...string) (InverterFile, error) {
		return ReadOND(strings.NewReader(edited(t, "inverter.ond", pairs...)))
	}
	// Only the first curve, as in the files of older versions.
	whole := text(t, "inverter.ond")
	from, to := strings.Index(whole, "    VNomEff="), strings.Index(whole, "  End of TConverter")
	one, err := ReadOND(strings.NewReader(whole[:from] + whole[to:]))
	if err != nil || len(one.Inverter.Curves) != 1 || one.Inverter.needsVoltage() {
		t.Fatalf("one curve: %v, %+v", err, one.Inverter)
	}
	if got := one.Inverter.AC([]DC{{150000, 0}}); got != 148515 {
		t.Errorf("one curve gives %g W", got)
	}
	// A curve that starts with power gets the start.
	if got, err := read("Point_1=300.0,0.0", "Point_1=1000.0,700.0"); err != nil || got.Inverter.Curves[0].Points[0] != (InverterPoint{DC: 500}) || len(got.Inverter.Curves[0].Points) != 10 {
		t.Errorf("a curve without 0: %v, %v", err, got.Inverter.Curves)
	}
	for name, test := range map[string]struct {
		pairs []string
		want  []PowerLimit
	}{
		"all":          {nil, []PowerLimit{{40, 250000}, {45, 250000}, {50, 225000}, {60, 90000}}},
		"no last":      {[]string{"    PLimAbs=90.000\n", ""}, []PowerLimit{{40, 250000}, {45, 250000}, {50, 225000}}},
		"unused":       {[]string{"TPLim1=50.0", "TPLim1=0.0", "PLim1=225.000", "PLim1=0.000"}, []PowerLimit{{40, 250000}, {45, 250000}, {60, 90000}}},
		"same air":     {[]string{"TPLim1=50.0", "TPLim1=45.0"}, []PowerLimit{{40, 250000}, {45, 250000}, {60, 90000}}},
		"more in cool": {[]string{"PMaxOUT=250.000", "PMaxOUT=275.000"}, []PowerLimit{{40, 275000}, {45, 250000}, {50, 225000}, {60, 90000}}},
		"none": {[]string{"PMaxOUT=250.000", "PMaxOUT=275.000", "    TPMax=40.0\n", "", "    TPNom=45.0\n", "", "    TPLim1=50.0\n", "", "    TPLimAbs=60.0\n", ""},
			[]PowerLimit{{0, 275000}}},
	} {
		if got, err := read(test.pairs...); err != nil || fmt.Sprint(got.Inverter.Limits) != fmt.Sprint(test.want) {
			t.Errorf("%s: %v, %v", name, err, got.Inverter.Limits)
		}
	}
	for part, pairs := range map[string][]string{
		"no PNomConv":             {"    PNomConv=250.000\n", ""},
		"no PSeuil":               {"    PSeuil=500.0\n", ""},
		"VNomEff has 2 voltages":  {"880.0,1174.0,1300.0,", "880.0,1174.0,"},
		"does not come after 88":  {"880.0,1174.0,1300.0,", "880.0,870.0,1300.0,"},
		"pvGInverter":             {"PVObject_=pvGInverter", "PVObject_=pvModule"},
		"the inverter has 25000 ": {"PNomConv=250.000", "PNomConv=25.000"},
		"number of trackers":      {"NbMPPT=12", "NbMPPT=0"},
	} {
		if _, err := read(pairs...); err == nil || !strings.HasPrefix(err.Error(), "OND file: ") || !strings.Contains(err.Error(), part) {
			t.Errorf("%s: %v", part, err)
		}
	}
}

// Whatever is missing, a file is refused or gives something that can be used.
func TestDamagedComponentFiles(t *testing.T) {
	accepted, refused := 0, 0
	for _, name := range []string{"module.pan", "inverter.ond"} {
		lines := strings.SplitAfter(text(t, name), "\n")
		for i := range lines {
			for _, content := range []string{strings.Join(lines[:i], ""), strings.Join(lines[:i], "") + strings.Join(lines[i+1:], ""),
				strings.Join(lines[:i], "") + "    " + strings.Join(lines[i:], "")} {
				module, wrongModule := ReadPAN(strings.NewReader(content))
				inverter, wrongInverter := ReadOND(strings.NewReader(content))
				var err error
				switch {
				case wrongModule == nil:
					err = module.Module.Validate()
				case wrongInverter == nil:
					err = inverter.Inverter.Validate()
				default:
					refused++
					continue
				}
				accepted++
				if err != nil {
					t.Errorf("%s, line %d: %v", name, i+1, err)
				}
			}
		}
	}
	if accepted < 50 || refused < 50 {
		t.Errorf("%d accepted, %d refused", accepted, refused)
	}
}

func TestSystemWithPVsystFiles(t *testing.T) {
	system := pvsystRoof(t)
	weather := madeUpWeather(144 * 10)
	hot := append([]Weather(nil), weather...)
	for i := range hot {
		hot[i].Air = 55
	}
	most := func(weather []Weather) float64 {
		outputs, err := system.Run(weather)
		if err != nil {
			t.Fatal(err)
		}
		highest := 0.0
		for i, out := range outputs {
			inputs := []DC{{out.Arrays[0].DC, out.Arrays[0].Voltage}}
			if want := system.Inverter.(CurveInverter).ACAt(inputs, weather[i].Air); out.AC != want {
				t.Fatalf("moment %d: %g W, not %g", i, out.AC, want)
			}
			highest = math.Max(highest, out.AC)
		}
		return highest
	}
	if cool, warm := most(weather), most(hot); !(cool > 157500 && warm == 157500) {
		t.Errorf("at most %g W in cool air and %g W at 55 °C", cool, warm)
	}
	year := wholeYear()
	for i := range year {
		year[i].Air += 40
	}
	yield, err := system.Yield(t.Context(), year, Life{Years: 1, Ageing: 2}, 0)
	if err != nil {
		t.Fatal(err)
	}
	system.Losses.Age = 1
	outputs, err := system.Run(year)
	if err != nil {
		t.Fatal(err)
	}
	system.Losses.Age = 0
	if got, want := yield.Energy[0], Energy(outputs, 3600e9); math.Abs(got/want-1) > 1e-9 {
		t.Errorf("%g kWh in a hot year, not %g", got, want)
	}

	system.Arrays[0].Source = Rated{Power: 200000, Temperature: -0.0034}
	if system.Validate() == nil {
		t.Error("three curves and a source without a voltage")
	}
	inverter := system.Inverter.(CurveInverter)
	inverter.Curves = inverter.Curves[:1]
	system.Inverter = inverter
	if err := system.Validate(); err != nil {
		t.Error(err)
	}
}
