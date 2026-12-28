package solarpv

import (
	"math"
	"strings"
	"testing"
)

// doubleSided are a field of fixed panels, one of fences that face east, and one of
// trackers.
func doubleSided() []System {
	var systems []System
	for _, a := range []Array{
		{Mount: Panel{30, 180}, Rows: Rows{Cover: 0.5}},
		{Mount: Panel{90, 90}, Rows: Rows{Cover: 0.2}},
		{Mount: Tracker{0, 180, 60, true}, Rows: Rows{Cover: 0.4}},
	} {
		a.Back, a.Source, a.Cover, a.Heating = Back{Share: 0.7, Loss: 0.05}, Rated{Power: 50000, Temperature: -0.003}, PlainGlass(), OpenRackGlassGlass()
		systems = append(systems, System{Place: Place{47.4, 8.5, 430}, Albedo: 0.3, Sky: EvenSky, Arrays: []Array{a}, Inverter: PVWattsInverter(60000)})
	}
	return systems
}

func TestBackMatchesPvlib(t *testing.T) {
	c := compare(t)
	var most [3]float64
	for number, system := range doubleSided() {
		for _, r := range reference(t, "back") {
			if int(r["case"]) != number {
				continue
			}
			weather := []Weather{{Time: r.time(), Light: Sunlight{r["ghi"], r["dni"], r["dhi"]}, Air: r["air"], Wind: r["wind"]}}
			outputs, err := system.Run(weather)
			if err != nil {
				t.Fatal(err)
			}
			out := outputs[0].Arrays[0]
			facing := Panel{180 - out.Panel.Tilt, turn(out.Panel.Azimuth + 180)}.AngleOfIncidence(outputs[0].Sun)
			back := out.Back.Direct*PlainGlass().Transmits(facing) + out.Back.Diffuse()
			front := out.Irradiance.Direct*PlainGlass().Transmits(out.Panel.AngleOfIncidence(outputs[0].Sun)) + out.Irradiance.Diffuse()
			c.near("front", front, r["exact_front"], 1e-6, r)
			c.near("back", back, r["exact_back"], 1e-6, r)
			c.near("both", out.CellIrradiance, r["exact_total"], 1e-6, r)
			c.near("front, with the short sums of pvlib", front, r["front"], 0.2, r)
			c.near("back, with the short sums of pvlib", back, r["back"], 0.2, r)
			most[number] = math.Max(most[number], back)

			system := system
			system.Sky = HayDavies
			if outputs, err = system.Run(weather); err != nil {
				t.Fatal(err)
			}
			// pvlib counts the bright sky around the sun as direct light.
			sky := Panel{180 - out.Panel.Tilt, turn(out.Panel.Azimuth + 180)}.SkyLight(outputs[0].Sun, weather[0].Light, Extraterrestrial(weather[0].Time), HayDavies)
			c.near("sky on the back by Hay and Davies", outputs[0].Arrays[0].Back.Sky-sky.AroundSun*(1-out.Shaded), r["even_back_sky"], 1e-6, r)
		}
	}
	t.Logf("most light on the back in W/m²: %v", most)
	if most[0] < 40 || most[1] < 400 || most[2] < 40 {
		t.Error("too little light on the back to compare")
	}
}

// Without pvlib: all light that comes in between two rows lands on a front, on a back
// or on the ground.
func TestNoLightIsLostBetweenRows(t *testing.T) {
	for _, system := range doubleSided() {
		system.Albedo = 0
		for _, cover := range []float64{0.2, 0.5, 0.9} {
			array := system.Arrays[0]
			array.Rows.Cover = cover
			system.Arrays = []Array{array}
			weather := madeUpWeather(600)
			lit := 0
			for i := range weather {
				// The weather has to be of this place, and to fit together exactly.
				sun := SunAt(weather[i].Time, system.Place, AirAt(system.Place.Altitude, weather[i].Air))
				light := &weather[i].Light
				if sun.ApparentZenith > 88 {
					*light = Sunlight{}
				}
				light.Global = light.Diffuse + light.Direct*math.Max(cosd(sun.ApparentZenith), 0)
			}
			outputs, err := system.Run(weather)
			if err != nil {
				t.Fatal(err)
			}
			for i, out := range outputs {
				a, light := out.Arrays[0], weather[i].Light
				if light.Global == 0 {
					continue
				}
				stand := array.Mount.Toward(out.Sun, array.Rows)
				lands := (a.Irradiance.Total()+a.Back.Total())*cover + array.Rows.groundLight(out.Sun, stand, light, false)
				if math.Abs(lands-light.Global) > 1e-9*light.Global {
					t.Errorf("cover %g: %g W/m² comes in and %g lands, for %+v", cover, light.Global, lands, out)
				}
				lit++
			}
			if lit < 100 {
				t.Errorf("only %d moments with light", lit)
			}
		}
	}
}

func TestBackAddsPower(t *testing.T) {
	weather := madeUpWeather(500)
	for number, system := range doubleSided() {
		both, err := system.Run(weather)
		if err != nil {
			t.Fatal(err)
		}
		array := system.Arrays[0]
		array.Back = Back{}
		system.Arrays = []Array{array}
		front, err := system.Run(weather)
		if err != nil {
			t.Fatal(err)
		}
		more, less := 0.0, 0.0
		for i := range both {
			with, without := both[i].Arrays[0], front[i].Arrays[0]
			if with.Irradiance != without.Irradiance || without.Back != (PanelIrradiance{}) || with.CellTemperature < without.CellTemperature {
				t.Fatalf("the back changes the front: %+v, %+v", with, without)
			}
			warming := with.Irradiance.Total() + with.Back.Total()*0.7*0.95
			if want := array.Heating.CellTemperature(warming, weather[i].Air, weather[i].Wind); math.Abs(with.CellTemperature-want) > 1e-9 {
				t.Fatalf("cells at %g °C, not at %g °C", with.CellTemperature, want)
			}
			more, less = more+both[i].DC, less+front[i].DC
		}
		t.Logf("system %d: the back adds %.1f%%", number, 100*(more/less-1))
		if more <= less*1.02 {
			t.Errorf("system %d: the back adds only %g to %g", number, more-less, less)
		}
	}
}

func TestBackRefusesWrongValues(t *testing.T) {
	for want, change := range map[string]func(*Array){
		"share of the back is 70": func(a *Array) { a.Back.Share = 70 }, // percent
		"loss of the back":        func(a *Array) { a.Back.Loss = math.NaN() },
		"need the cover":          func(a *Array) { a.Rows.Cover = 0 },
	} {
		system := doubleSided()[0]
		change(&system.Arrays[0])
		if _, err := system.Run(nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}
