package solarpv

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestSnowMatchesPvlib(t *testing.T) {
	c := compare(t)
	rows := reference(t, "snow")
	unknown, known := make([]SnowMoment, len(rows)), make([]SnowMoment, len(rows))
	for i, r := range rows {
		known[i] = SnowMoment{Time: r.time(), Fall: r["fall"], Depth: r["depth"], Irradiance: r["light"], Air: r["air"]}
		unknown[i] = known[i]
		unknown[i].Depth = -1
	}
	usual := UsualSnow(35)
	usual.Covered = 0.4
	covers := usual.Cover(unknown)
	other := SnowSlide{Tilt: 20, Falls: 0.8, Depth: 0.7, Melts: -80, Slides: 0.197}.Cover(known)
	for i, r := range rows {
		c.near("cover", covers[i], r["cover"], 1e-12, r)
		c.near("cover with the depth", other[i], r["cover_depth"], 1e-12, r)
		c.near("loss", SnowLoss(r["cover"], 3), r["loss"], 1e-12, r)
	}

	rows = reference(t, "snow_months")
	months := make([]SnowMonth, len(rows))
	for i, r := range rows {
		months[i] = SnowMonth{Fall: r["fall"], Events: r["events"], Humidity: r["humidity"], Air: r["air"], Irradiance: r["light"]}
	}
	for i, loss := range (SnowRack{Tilt: 25, Length: 3.2, LowerEdge: 0.7, Strings: 0.75}).Loss(months) {
		c.near("loss of a month", loss, rows[i]["loss"], 1e-12, rows[i])
	}
}

func TestDirtMatchesPvlib(t *testing.T) {
	c := compare(t)
	rows := reference(t, "dirt")
	moments := make([]DirtMoment, len(rows))
	for i, r := range rows {
		moments[i] = DirtMoment{Time: r.time(), Rain: r["rain"], Fine: r["fine"], Coarse: r["coarse"]}
	}
	steady := UsualDirt()
	steady.Before = 0.01
	for name, losses := range map[string][]float64{
		"settling":      UsualSettling(22, 1.5).Loss(moments),
		"settling_long": SettlingDirt{Tilt: 0, Cleans: 7, Within: 5 * time.Hour, FineSpeed: 0.002, CoarseSpeed: 0.007}.Loss(moments),
		"steady":        steady.Loss(moments, rows[700].time(), rows[1900].time()),
		"steady_fast":   SteadyDirt{PerDay: 0.02, Cleans: 8, Within: 8 * time.Hour, Clean: 72 * time.Hour, Most: 0.1}.Loss(moments),
	} {
		for i, r := range rows {
			c.near(name, losses[i], r[name], 1e-11, r)
		}
	}
	// Washing between two moments counts at the next one.
	washed := steady.Loss(moments[:3], moments[1].Time.Add(time.Minute))
	if washed[1] == 0 || washed[2] != 0 {
		t.Errorf("washed between the second and the third moment: %v", washed)
	}
}

func TestHeatMatchesPvlib(t *testing.T) {
	c := compare(t)
	sky := SkyHeating{FaimanHeating{27, 5}, 0.8, 0.9}
	for _, r := range reference(t, "heat") {
		c.near("heat to the sky", sky.CellTemperatureUnder(r["light"], r["air"], r["wind"], r["infrared"]), r["sky"], 1e-10, r)
		roof := RoofHeating{Nominal: 46, Efficiency: 0.19, Absorption: 0.9, Storeys: int(r["storeys"]), Gap: r["gap"] * 0.0254}
		c.near("roof", roof.CellTemperature(r["light"], r["air"], r["wind"]), r["roof"], 1e-10, r)
		c.near("wind at a height", WindAt(r["wind"], 10, 3, 0.2), r["at_height"], 1e-12, r)
		for name, k := range map[string][6]float64{"huld_csi": HuldSilicon, "huld_cis": HuldCIS, "huld_cdte": HuldCdTe} {
			c.near(name, HuldModule{5000, k}.DC(r["light"], r["cell"]).Power, math.Max(r[name], 0), 1e-9, r)
		}
		adr := ADRModule{Power: 5000, Scale: 0.98, Dark: -5.8, Temperature: 0.021, Series: 0.04, Shunt: 0.08}
		c.near("ADR", adr.DC(r["light"], r["cell"]).Power, r["adr"], 1e-8, r)
		c.near("transformer", Transformer{50000, 0.003, 0.012}.Out(r["power"]), r["transformer"], 1e-8, r)
		c.near("water", WaterAlbedo(r["elevation"], 0.16, 0.70), r["water"], 1e-12, r)
	}
}

func TestSlowHeatMatchesPvlib(t *testing.T) {
	c := compare(t)
	rows := reference(t, "slow")
	moments := make([]HeatMoment, len(rows))
	cells, wind := make([]float64, len(rows)), make([]float64, len(rows))
	for i, r := range rows {
		moments[i] = HeatMoment{r.time(), r["light"], r["air"], r["wind"]}
		cells[i], wind[i] = r["cell"], r["wind"]
	}
	for name, got := range map[string][]float64{
		"smooth":    SmoothTemperature(cells, wind, 5*time.Minute, 14),
		"smooth_15": SmoothTemperature(cells, wind, 15*time.Minute, 11.1),
		"cell":      SmoothTemperature(cells, wind, 20*time.Minute, 11.1),
		"rack":      UsualSlowHeating(45, 25).CellTemperatures(moments),
		"roof":      SlowHeating{52, 8, 10, 60, 1, 1.7, 0.8, 0.9}.CellTemperatures(moments),
	} {
		for i, r := range rows {
			c.near(name, got[i], r[name], 1e-8, r)
		}
	}
}

func TestShortSeries(t *testing.T) {
	now := time.Unix(1800000000, 0)
	if none := UsualSnow(30).Cover(nil); len(none) != 0 {
		t.Errorf("no moments: %v", none)
	}
	if cover := UsualSnow(30).Cover([]SnowMoment{{Time: now, Fall: 2, Depth: -1}}); cover[0] != 1 {
		t.Errorf("2 cm of snow in one hour cover %v", cover)
	}
	if loss := UsualDirt().Loss([]DirtMoment{{Time: now}}); loss[0] != 0 {
		t.Errorf("dirt at the start: %v", loss)
	}
	if one := UsualSlowHeating(45, 30).CellTemperatures([]HeatMoment{{now, 800, 20, 1}}); !(one[0] > 30 && one[0] < 60) {
		t.Errorf("one hour of sun gives %v °C", one)
	}
}

// changed runs a roof with and without a change of the weather and the system.
func changed(t *testing.T, change func(*System, *Weather)) (before, after []Output) {
	t.Helper()
	system, weather := roof(t), madeUpWeather(200)
	before, err := system.Run(weather)
	if err != nil {
		t.Fatal(err)
	}
	for i := range weather {
		change(&system, &weather[i])
	}
	after, err = system.Run(weather)
	if err != nil {
		t.Fatal(err)
	}
	return before, after
}

func TestWeatherChangesTheOutput(t *testing.T) {
	same := func(what string, got, want float64) {
		t.Helper()
		if math.Abs(got-want) > 1e-9*math.Max(1, math.Abs(want)) {
			t.Fatalf("%s: %g, not %g", what, got, want)
		}
	}
	before, after := changed(t, func(_ *System, w *Weather) { w.Dirt = 0.05 })
	for i := range after {
		same("light through dirt", after[i].Arrays[0].CellIrradiance, 0.95*before[i].Arrays[0].CellIrradiance)
		same("temperature with dirt", after[i].Arrays[0].CellTemperature, before[i].Arrays[0].CellTemperature)
	}
	before, after = changed(t, func(_ *System, w *Weather) { w.Snow = 0.5 })
	for i := range after {
		same("power with snow", after[i].DC, 0.5*before[i].DC)
	}
	before, after = changed(t, func(_ *System, w *Weather) { w.Albedo = 0.6 })
	for i := range after {
		same("light from the ground", after[i].Arrays[0].Irradiance.Ground, 3*before[i].Arrays[0].Irradiance.Ground)
	}
	sky := SkyHeating{FaimanHeating{25, 6.84}, 0.88, 1}
	before, after = changed(t, func(s *System, w *Weather) { s.Arrays[0].Heating, w.Infrared = sky, 300 })
	for i := range after {
		up := stefanBoltzmann * math.Pow(madeUpWeather(200)[i].Air+freezing, 4)
		want := sky.CellTemperature(before[i].Arrays[0].Irradiance.Total()-0.88*(up-300), madeUpWeather(200)[i].Air, madeUpWeather(200)[i].Wind)
		same("temperature under a cold sky", after[i].Arrays[0].CellTemperature, want)
	}
	behind := Transformer{Rating: 10000, NoLoad: 0.003, Load: 0.01}
	before, after = changed(t, func(s *System, _ *Weather) { s.Transformer = behind })
	for i := range after {
		same("power after the transformer", after[i].AC, behind.Out(before[i].AC))
		out := after[i].AC / behind.Rating
		same("losses of the transformer", before[i].AC/behind.Rating, out+behind.NoLoad+behind.Load*out*out)
	}
}

func TestChangesRefuseWrongValues(t *testing.T) {
	for want, change := range map[string]func(*System, *Weather){
		"dirt is 2":                 func(_ *System, w *Weather) { w.Dirt = 2 },
		"snow is -1":                func(_ *System, w *Weather) { w.Snow = -1 },
		"albedo is 65":              func(_ *System, w *Weather) { w.Albedo = 65 },
		"infrared light is":         func(_ *System, w *Weather) { w.Infrared = math.NaN() },
		"rating of the transformer": func(s *System, _ *Weather) { s.Transformer.Rating = -1 },
		"constant of the heating":   func(s *System, _ *Weather) { s.Arrays[0].Heating = SkyHeating{} },
		"storeys is 0":              func(s *System, _ *Weather) { s.Arrays[0].Heating = RoofHeating{Nominal: 45, Absorption: 0.9} },
		"power is 0":                func(s *System, _ *Weather) { s.Arrays[0].Source = HuldModule{} },
		"scale is 0":                func(s *System, _ *Weather) { s.Arrays[0].Source = ADRModule{Power: 5000} },
		"source that knows the volta": func(s *System, _ *Weather) {
			s.Arrays[0].Source, s.Inverter = HuldModule{5000, HuldSilicon}, sandiaRoofs(t).Inverter
		},
	} {
		system, weather := roof(t), madeUpWeather(1)
		change(&system, &weather[0])
		if _, err := system.Run(weather); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}
