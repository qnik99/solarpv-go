package solarpv

import (
	"context"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestYieldMatchesManyMadeUpLives(t *testing.T) {
	c := compare(t)
	rows := reference(t, "lifetime")
	y := Yield{Uncertainty: UsualUncertainty()}
	for _, r := range rows {
		if r["chance"] == 50 {
			y.Energy = append(y.Energy, r["expected"])
		}
	}
	furthest := 0.0
	for _, r := range rows {
		year, chance := int(r["year"]), r["chance"]
		one, mean := y.InYear(year, chance), y.Total(year, chance)/r["year"]
		// Four times the usual error of a million lives, from the deviation and how rare
		// the lives around this chance are.
		p, z := chance/100, r["deviations"]
		noise := 4 * math.Sqrt(p*(1-p)/1e6) * math.Sqrt(2*math.Pi) * math.Exp(z*z/2)
		c.near("one year", one, r["one_added"], noise*(y.InYear(year, 50)-y.InYear(year, 90))/1.28, r)
		c.near("mean of the years so far", mean, r["total_added"]/r["year"], noise*(y.Total(year, 50)-y.Total(year, 90))/1.28/r["year"], r)
		furthest = math.Max(furthest, math.Max(math.Abs(one/r["one_added"]-1), math.Abs(mean*r["year"]/r["total_added"]-1)))
		// Shares that multiply make very bad cases a little less bad.
		most := 0.005
		if chance > 90 {
			most = 0.02
		}
		c.near("one year, multiplied", one, r["one"], most*r["expected"], r)
		c.near("mean of the years so far, multiplied", mean, r["total"]/r["year"], most*r["expected"], r)
		plain := Yield{Energy: []float64{1000}, Uncertainty: Uncertainty{YearToYear: 10}}
		c.near("normal distribution", plain.InYear(1, chance), 1000-100*r["deviations"], 1e-9, r)
	}
	t.Logf("furthest from the simulation: %.2f%%", furthest*100)
}

// The example of Solargis, "How to calculate P90 PV energy yield estimates", with
// uncertainties that are already the ones of P90: 1705 kWh, 3.5%, 5% and 3.2% give 1588.
func TestYieldGivesAPublishedP90(t *testing.T) {
	const p90 = 1.2815515655446004
	y := Yield{Energy: []float64{1705}, Uncertainty: Uncertainty{Light: 3.5 / p90, Other: 5 / p90, YearToYear: 3.2 / p90}}
	if got := y.InYear(1, 90); math.Abs(got-1705*(1-0.0689)) > 0.1 {
		t.Errorf("P90 is %g kWh", got)
	}
}

func TestUncertaintyOfTheYears(t *testing.T) {
	energy := make([]float64, 16)
	for i := range energy {
		energy[i] = 1000
	}
	below := func(u Uncertainty, years int) float64 { // standard deviations in percent of the mean year
		y := Yield{Energy: energy, Uncertainty: u}
		return (y.Total(years, 50) - y.Total(years, 100*0.5*(1+math.Erf(1/math.Sqrt2)))) / float64(years) / 10
	}
	for _, test := range []struct {
		name  string
		u     Uncertainty
		years int
		want  float64
	}{
		{"weather of one year", Uncertainty{YearToYear: 6}, 1, 6},
		{"weather over 16 years", Uncertainty{YearToYear: 6}, 16, 1.5},
		{"the same error in all years", Uncertainty{Light: 3, Rating: 4}, 16, 5},
		{"ageing over 16 years", Uncertainty{Ageing: 0.5}, 16, 0.5 * 8},
		{"ageing and trend", Uncertainty{Ageing: 0.3, Trend: 0.4}, 16, 0.5 * 8},
		{"all together", Uncertainty{Light: 3, Ageing: 0.5, YearToYear: 48}, 16, 13},
	} {
		if got := below(test.u, test.years); math.Abs(got-test.want) > 1e-9 {
			t.Errorf("%s: %g%%, not %g%%", test.name, got, test.want)
		}
	}
	// Each step counts in the same way.
	kinds := reflect.TypeFor[Uncertainty]()
	for i := range kinds.NumField() {
		var u Uncertainty
		reflect.ValueOf(&u).Elem().Field(i).SetFloat(2)
		want := 2.0
		if name := kinds.Field(i).Name; name == "Ageing" || name == "Trend" {
			want = 1 // half a year has passed in the middle of the first
		}
		if got := below(u, 1); math.Abs(got-want) > 1e-9 {
			t.Errorf("only %s: %g%%", kinds.Field(i).Name, got)
		}
		reflect.ValueOf(&u).Elem().Field(i).SetFloat(-1)
		if u.Validate() == nil {
			t.Errorf("%s of -1 is allowed", kinds.Field(i).Name)
		}
	}
}

// wholeYear is hourly weather for each hour of a year.
func wholeYear() []Weather {
	weather := make([]Weather, 8760)
	place := Place{52.23, 21.01, 110}
	for i := range weather {
		moment := time.Date(2027, 1, 1, i, 30, 0, 0, time.UTC)
		weather[i] = Weather{Time: moment, Air: 9 - 12*math.Cos(float64(i)*2*math.Pi/8760), Wind: float64(i % 7)}
		if sun := SunAt(moment, place, Air{}); sun.Zenith < 88 {
			weather[i].Light = SplitGlobal(1000*cosd(sun.Zenith)*float64(1+i%5)/5, sun.Zenith, Extraterrestrial(moment))
		}
	}
	return weather
}

// Each year has to give what the whole calculation gives with the loss of that age.
func TestYieldIsTheRunOfEachYear(t *testing.T) {
	weather := wholeYear()
	limited := chainSystems()[0]
	limited.Inverter = PVWattsInverter(4000)
	used := chainSystems()[1]
	used.Losses.Age, used.Transformer = 7, Transformer{Rating: 9000, NoLoad: 0.002, Load: 0.01}
	for name, system := range map[string]System{"plain": chainSystems()[0], "limited": limited, "used": used, "sandia": sandiaRoofs(t)} {
		life := Life{Years: 3, Ageing: 2, Uncertainty: UsualUncertainty()}
		y, err := system.Yield(t.Context(), weather, life, 0)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(y.Energy) != 3 || y.Uncertainty != life.Uncertainty {
			t.Fatalf("%s: %+v", name, y)
		}
		start := system.Losses.Age
		for i, age := range []float64{1, 3, 5} { // in the middle of each year
			system.Losses.Age = start + age
			outputs, err := system.Run(weather)
			if err != nil {
				t.Fatal(err)
			}
			if want := Energy(outputs, time.Hour); math.Abs(y.Energy[i]-want) > 1e-9*want {
				t.Errorf("%s, year %d: %g kWh, not %g", name, i+1, y.Energy[i], want)
			}
		}
		if lost := 1 - y.Energy[2]/y.Energy[0]; name == "limited" && !(lost > 0.005 && lost < 0.035) {
			t.Errorf("with a limit, 4%% less DC power costs %g%% of the energy", lost*100)
		}
	}
}

func TestYieldWithAnyNumberOfWorkers(t *testing.T) {
	weather, system, life := wholeYear(), chainSystems()[1], Life{Years: 25, Ageing: 0.6}
	want, err := system.Yield(t.Context(), weather, life, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, workers := range []int{0, 2, 7, 100} {
		if got, err := system.Yield(t.Context(), weather, life, workers); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%d workers: another result, error %v", workers, err)
		}
	}
	ended, end := context.WithCancel(t.Context())
	end()
	if _, err := system.Yield(ended, weather, life, 0); !errors.Is(err, context.Canceled) {
		t.Errorf("after the end of the context: %v", err)
	}
}

func TestYieldRefusesImpossibleValues(t *testing.T) {
	weather, system := wholeYear(), chainSystems()[0]
	quarters := make([]Weather, 0, 4*8760)
	for _, w := range weather {
		for range 4 {
			quarters = append(quarters, w)
		}
	}
	good := Life{Years: 25, Ageing: 0.6}
	broken := system
	broken.Inverter = nil
	used := system
	used.Losses.Age = 90
	for want, test := range map[string]struct {
		system  System
		weather []Weather
		life    Life
	}{
		"years is 0":                           {system, weather, Life{Ageing: 0.6}},
		"ageing in percent a year is -1":       {system, weather, Life{Years: 25, Ageing: -1}},
		"ageing in percent a year is NaN":      {system, weather, Life{Years: 25, Ageing: math.NaN()}},
		"nothing is left of the panels after":  {used, weather, Life{Years: 25, Ageing: 0.6}},
		"an uncertainty in percent is -2":      {system, weather, Life{Years: 25, Uncertainty: Uncertainty{Light: -2}}},
		"the weather has 364.0 days":           {system, weather[:364*24], good},
		"the weather has 0.0 days":             {system, quarters, good},
		"the weather is not a whole year":      {system, nil, good},
		"no inverter":                          {broken, weather, good},
		"weather 5: global irradiance is 3000": {system, changedWeather(weather, 5), good},
	} {
		y, err := test.system.Yield(t.Context(), test.weather, test.life, 1)
		if err == nil || !strings.Contains(err.Error(), want) || y.Energy != nil {
			t.Errorf("%s: %v", want, err)
		}
	}
}

func changedWeather(weather []Weather, i int) []Weather {
	other := append([]Weather(nil), weather...)
	other[i].Light.Global = 3000
	return other
}

func TestSpread(t *testing.T) {
	mean, percent := Spread([]float64{900, 1000, 1100, 1000}) // √(20000/3)
	if math.Abs(mean-1000) > 1e-9 || math.Abs(percent-8.16496580927726) > 1e-12 {
		t.Errorf("%g kWh and %g%%", mean, percent)
	}
	if _, percent := Spread([]float64{1000}); !math.IsNaN(percent) {
		t.Errorf("one year has a spread of %g%%", percent)
	}
}
