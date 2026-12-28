package solarpv

import (
	"encoding/csv"
	"maps"
	"math"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"
)

// The files in testdata hold values of pvlib python 0.16.2. See tools/reference.

type row map[string]float64

func reference(t testing.TB, name string) []row {
	t.Helper()
	file, err := os.Open("testdata/" + name + ".csv")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	lines, err := csv.NewReader(file).ReadAll()
	if err != nil || len(lines) < 2 {
		t.Fatalf("%s: %d lines, %v", name, len(lines), err)
	}
	rows := make([]row, len(lines)-1)
	for i, line := range lines[1:] {
		rows[i] = row{}
		for j, text := range line {
			if rows[i][lines[0][j]], err = strconv.ParseFloat(text, 64); err != nil {
				t.Fatal(err)
			}
		}
	}
	return rows
}

func (r row) time() time.Time { return time.Unix(int64(r["unix"]), 0) }

// comparison keeps the largest difference of each quantity and reports it.
type comparison struct {
	t     *testing.T
	worst map[string]float64
}

func compare(t *testing.T) *comparison {
	c := &comparison{t, map[string]float64{}}
	t.Cleanup(func() {
		for _, name := range slices.Sorted(maps.Keys(c.worst)) {
			t.Logf("largest difference of %s: %.1e", name, c.worst[name])
		}
	})
	return c
}

func (c *comparison) near(name string, got, want, tolerance float64, r row) {
	c.t.Helper()
	if math.IsNaN(got) && math.IsNaN(want) {
		return
	}
	difference := math.Abs(got - want)
	if !(difference <= tolerance) {
		c.t.Fatalf("%s = %v, pvlib gives %v, for %v", name, got, want, r)
	}
	c.worst[name] = math.Max(c.worst[name], difference)
}

func TestSunMatchesPvlib(t *testing.T) {
	c := compare(t)
	for _, r := range reference(t, "sun") {
		place := Place{r["latitude"], r["longitude"], r["altitude"]}
		sun := SunAt(r.time(), place, Air{r["pressure"], r["temperature"]})
		c.near("zenith", sun.Zenith, r["zenith"], 1e-7, r)
		c.near("apparent zenith", sun.ApparentZenith, r["apparent_zenith"], 1e-7, r)
		c.near("elevation", sun.Elevation, r["elevation"], 1e-7, r)
		c.near("apparent elevation", sun.ApparentElevation, r["apparent_elevation"], 1e-7, r)
		// Near the pole or with the sun straight above, a tiny step turns the azimuth far.
		turned := math.Remainder(sun.Azimuth-r["azimuth"], 360) * sind(r["zenith"]) * cosd(r["latitude"])
		c.near("azimuth", turned, 0, 1e-7, r)
		c.near("equation of time", sun.EquationOfTime, r["equation_of_time"], 1e-6, r)
		c.near("distance", EarthSunDistance(r.time()), r["distance"], 1e-12, r)
		c.near("extraterrestrial", Extraterrestrial(r.time()), r["extra"], 1e-9, r)
	}
}

func TestPanelMatchesPvlib(t *testing.T) {
	c := compare(t)
	models := map[string]SkyModel{"isotropic": EvenSky, "haydavies": HayDavies, "reindl": Reindl,
		"klucher": Klucher, "perez": Perez}
	for _, r := range reference(t, "panel") {
		sun := SunPosition{ApparentZenith: r["zenith"], Azimuth: r["sun_azimuth"]}
		panel := Panel{r["tilt"], r["azimuth"]}
		light := Sunlight{Global: r["ghi"], Direct: r["dni"], Diffuse: r["dhi"]}
		c.near("angle of incidence", panel.AngleOfIncidence(sun), r["aoi"], 1e-6, r)
		c.near("air mass", AirMass(r["zenith"]), r["airmass"], 1e-9, r)
		c.near("absolute air mass", AbsoluteAirMass(AirMass(r["zenith"]), 90000), r["absolute_airmass"], 1e-9, r)
		for name, model := range models {
			on := panel.Irradiance(sun, light, r["extra"], r["albedo"], model)
			c.near("direct", on.Direct, r["direct"], 1e-8, r)
			c.near("ground", on.Ground, r["ground"], 1e-8, r)
			c.near(name, on.Sky, r[name], 1e-8, r)
			if model == Klucher {
				continue // pvlib gives no parts for this one
			}
			sky := panel.SkyLight(sun, light, r["extra"], model)
			c.near(name+" even", sky.Even, r[name+"_isotropic"], 1e-8, r)
			c.near(name+" around sun", sky.AroundSun, r[name+"_circumsolar"], 1e-8, r)
			c.near(name+" horizon", sky.Horizon, r[name+"_horizon"], 1e-8, r)
		}
	}
}

func TestSplitMatchesPvlib(t *testing.T) {
	c := compare(t)
	for _, r := range reference(t, "split") {
		light := SplitGlobal(r["ghi"], r["zenith"], r["extra"])
		c.near("direct", light.Direct, r["dni"], 1e-8, r)
		c.near("diffuse", light.Diffuse, r["dhi"], 1e-9, r)
		c.near("clearness", ClearnessIndex(r["ghi"], r["zenith"], r["extra"]), r["kt"], 1e-12, r)
	}
}

func TestCoverMatchesPvlib(t *testing.T) {
	c := compare(t)
	covers := map[string]Cover{"plain": PlainGlass(), "thick": Glass{1.6, 10, 0.004, 0},
		"coated": Glass{1.526, 4, 0.002, 1.29}, "none": Glass{1, 4, 0.002, 0},
		"ashrae": ASHRAECover(0.05), "martin_ruiz": MartinRuizCover(0.16)}
	for _, r := range reference(t, "cover") {
		for name, cover := range covers {
			c.near(name, cover.Transmits(r["aoi"]), r[name], 1e-10, r)
		}
	}
}

func TestHeatingMatchesPvlib(t *testing.T) {
	c := compare(t)
	models := map[string]Heating{"open_rack_glass_glass": OpenRackGlassGlass(),
		"close_mount_glass_glass": CloseRoofGlassGlass(), "open_rack_glass_polymer": OpenRackGlassPolymer(),
		"insulated_back_glass_polymer": InsulatedGlassPolymer(), "faiman": FaimanHeating{25, 6.84},
		"pvsyst": PVsystHeating{20, 1.2, 0.2, 0.88}, "ross": NominalHeating(45)}
	for _, r := range reference(t, "heating") {
		for name, model := range models {
			c.near(name, model.CellTemperature(r["light"], r["air"], r["wind"]), r[name], 1e-10, r)
		}
	}
}

func TestPowerMatchesPvlib(t *testing.T) {
	c := compare(t)
	efficient := PVWattsInverter(5000)
	efficient.Nominal = 0.985
	for _, r := range reference(t, "power") {
		c.near("DC", Rated{Power: 5000, Temperature: -0.0035}.DC(r["light"], r["cell"]).Power, r["dc"], 1e-9, r)
		c.near("DC, low light", Rated{5000, -0.0035, 0.02}.DC(r["light"], r["cell"]).Power, r["low_light"], 1e-9, r)
		c.near("AC", PVWattsInverter(5000).AC([]DC{{Power: r["into"]}}), r["ac"], 1e-9, r)
		c.near("AC, 98.5%", efficient.AC([]DC{{Power: r["into"]}}), r["ac98"], 1e-9, r)
	}
	r := reference(t, "losses")[0]
	c.near("usual losses", PVWattsLosses().Total(), r["usual"], 1e-10, r)
	c.near("other losses", Losses{1, 0, 4, 1, 1.5, 0.2, 2, -1, 5, 0}.Total(), r["other"], 1e-10, r)
}

// chainSystems are the systems that tools/reference/generate.py gave to ModelChain.
func chainSystems() []System {
	system := func(place Place, sky SkyModel, limit float64, arrays ...Array) System {
		return System{Place: place, Albedo: 0.2, Sky: sky, Arrays: arrays, Losses: PVWattsLosses(), Inverter: PVWattsInverter(limit)}
	}
	array := func(tilt, azimuth, watts float64, heating Heating) Array {
		return Array{Mount: Panel{tilt, azimuth}, Source: Rated{Power: watts, Temperature: -0.0035}, Cover: PlainGlass(), Heating: heating}
	}
	return []System{
		system(Place{52.23, 21.01, 110}, Perez, 8000, array(35, 180, 9000, OpenRackGlassPolymer())),
		system(Place{40.42, -3.70, 650}, HayDavies, 8500, array(10, 90, 6000, CloseRoofGlassGlass()), array(10, 270, 4000, CloseRoofGlassGlass())),
		system(Place{-33.87, 151.2, 20}, Perez, 6000, array(25, 0, 5000, OpenRackGlassGlass())),
		system(Place{69.65, 18.96, 10}, Reindl, 3000, array(90, 200, 3000, InsulatedGlassPolymer())),
	}
}

// The whole calculation has to agree with ModelChain, which joins the steps itself.
func TestSystemMatchesModelChain(t *testing.T) {
	c := compare(t)
	rows := reference(t, "chain")
	for number, system := range chainSystems() {
		var weather []Weather
		var want []row
		for _, r := range rows {
			if int(r["case"]) == number {
				want = append(want, r)
				weather = append(weather, Weather{Time: r.time(), Light: Sunlight{r["ghi"], r["dni"], r["dhi"]}, Air: r["air"], Wind: r["wind"]})
			}
		}
		outputs, err := system.Run(weather)
		if err != nil {
			t.Fatal(err)
		}
		var energy float64
		for i, out := range outputs {
			c.near("cell temperature", out.Arrays[0].CellTemperature, want[i]["cell"], 1e-8, want[i])
			c.near("DC", out.DC, want[i]["dc"], 1e-6, want[i])
			c.near("AC", out.AC, want[i]["ac"], 1e-6, want[i])
			energy += out.AC
		}
		if len(outputs) != 288 || energy <= 0 {
			t.Fatalf("system %d: %d moments with %g Wh", number, len(outputs), energy)
		}
	}
}
