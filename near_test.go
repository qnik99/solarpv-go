package solarpv

import (
	"math"
	"math/rand/v2"
	"strings"
	"testing"
)

func TestMixedStringsMatchPvlib(t *testing.T) {
	c := compare(t)
	modules := listedModules(t)
	for _, r := range reference(t, "mixed") {
		s := Strings{Module: modules[int(r["module"])].Module, Series: int(r["series"]), Parallel: int(r["parallel"]), Cable: r["cable"]}
		var light []float64
		for i := range s.Parallel {
			for k, name := range []string{"light0", "light1", "light2", "light3"} {
				for range int(r["n"+string(rune('0'+i))+string(rune('0'+k))]) {
					light = append(light, r[name])
				}
			}
			own := light[i*s.Series*3:]
			rand.New(rand.NewPCG(1, 2)).Shuffle(len(own), func(a, b int) { own[a], own[b] = own[b], own[a] })
		}
		point := s.operateMixed(light, 3, r["cell"])
		c.near("power, relative", point.Power()/r["power"], 1, 1e-5, r)
		s.Input = Input{TrackLow: r["low"], TrackHigh: r["high"]}
		limited := s.operateMixed(light, 3, r["cell"])
		c.near("power in the tracking range, relative", limited.Power()/r["limited"], 1, 2e-4, r)
		if limited.Voltage < r["low"]-1e-3 || limited.Voltage > r["high"]+1e-3 {
			t.Errorf("%g V is not in the range from %g to %g V", limited.Voltage, r["low"], r["high"])
		}
		s.Input = Input{MaxCurrent: point.Current / 2}
		if less := s.operateMixed(light, 3, r["cell"]); math.Abs(less.Current-point.Current/2) > 1e-6 || less.Voltage <= point.Voltage || less.Power() >= point.Power() {
			t.Errorf("half of the current of %+v gives %+v", point, less)
		}
	}
}

func TestEvenLightNeedsNoBypass(t *testing.T) {
	random := rand.New(rand.NewPCG(3, 4))
	modules := listedModules(t)
	for i := range 100 {
		s := Strings{Module: modules[i].Module, Series: 1 + random.IntN(20), Parallel: 1 + random.IntN(3), Cable: random.Float64()}
		if i%2 == 0 {
			s.Input = Input{TrackLow: 20 * float64(s.Series), TrackHigh: 30 * float64(s.Series), MaxCurrent: 8 * float64(s.Parallel)}
		}
		light := make([]float64, s.Series*s.Parallel*3)
		for j := range light {
			light[j] = 900
		}
		even, mixed := s.Operate(900, 40), s.operateMixed(light, 3, 40)
		if math.Abs(even.Power()-mixed.Power()) > 1e-6*even.Power() {
			t.Errorf("%+v: %+v with one curve, %+v with groups", s, even, mixed)
		}
	}
	dark := Strings{Module: modules[0].Module, Series: 2, Parallel: 1}
	if point := dark.operateMixed(make([]float64, 6), 3, 20); point != (Point{}) {
		t.Errorf("in the dark: %+v", point)
	}
}

func TestCableTakesPower(t *testing.T) {
	module := listedModules(t)[0].Module
	free := Strings{Module: module, Series: 15, Parallel: 2}
	wired := free
	wired.Cable = CopperCable(60, 4, 45)
	if math.Abs(wired.Cable-0.568) > 0.001 {
		t.Errorf("60 m of 4 mm² copper have %g Ω", wired.Cable)
	}
	before, after := free.Operate(900, 45), wired.Operate(900, 45)
	// The modules at the same current, less what the cables turn into heat.
	current := after.Current / 2
	want := 15*module.At(900, 45).VoltageAt(current)*after.Current - 2*wired.Cable*current*current
	if math.Abs(after.Power()-want) > 1e-6 {
		t.Errorf("%g W, not %g", after.Power(), want)
	}
	// The way of pvlib keeps the old current. The best current can only be better, by little.
	simple := before.Power() - 2*wired.Cable*square(before.Current/2)
	if after.Power() < simple || after.Power() > simple*1.0001 {
		t.Errorf("%g W, and %g W at the current without cables", after.Power(), simple)
	}
}

func TestObstaclesByTheWayOfTheLight(t *testing.T) {
	random := rand.New(rand.NewPCG(5, 6))
	between := func(low, high float64) float64 { return low + (high-low)*random.Float64() }
	hits := map[bool]int{}
	for range 4000 {
		east, north, bottom, turned := between(-3, 3), between(-3, 3), between(-2, 1), between(0, 360)
		box := Box{east, north, bottom, bottom + between(0.5, 4), between(0.3, 3), between(0.3, 3), turned}
		post := Post{east, north, bottom, bottom + between(0.5, 4), between(0.2, 1.5), 0.3}
		from := [3]float64{between(-3, 3), between(-3, 3), between(-1, 1)}
		toward := SunPosition{ApparentZenith: between(0, 90), Azimuth: between(0, 360)}.toward()
		inBox, inPost := false, false
		for step := range 3000 {
			d := float64(step) * 0.005
			x, y, z := from[0]+d*toward[0]-east, from[1]+d*toward[1]-north, from[2]+d*toward[2]
			across, along := x*cosd(turned)-y*sind(turned), x*sind(turned)+y*cosd(turned)
			inBox = inBox || math.Abs(across) < box.Width/2 && math.Abs(along) < box.Depth/2 && z > box.Bottom && z < box.Top
			inPost = inPost || math.Hypot(x, y) < post.Radius && z > post.Bottom && z < post.Top
		}
		// Steps can miss a corner, but never hit where nothing is.
		boxHides, postHides := box.Hides(from, toward), post.Hides(from, toward)
		if inBox && boxHides != 1 || inPost && math.Abs(postHides-0.7) > 1e-12 {
			t.Fatalf("%+v and %+v do not hide the sun from %v toward %v", box, post, from, toward)
		}
		hits[inBox == (boxHides > 0)]++
		hits[inPost == (postHides > 0)]++
	}
	if hits[false] > 60 {
		t.Errorf("%d of %d differ", hits[false], hits[false]+hits[true])
	}
	up := [3]float64{0, 0, 1}
	if (Post{Radius: 1, Top: 2}).Hides([3]float64{0.5, 0, 0}, up) != 1 || (Post{Radius: 1, Top: 2}).Hides([3]float64{1.5, 0, 0}, up) != 0 {
		t.Error("the sun straight above a post")
	}
}

// chimney is a flat array of 4 by 2 modules, 1 m wide and 2 m high, with a wall to its
// south that is 1 m high.
func chimney() Near {
	return Near{Layout{Across: 4, Up: 2, Width: 1, Height: 2, Groups: 3}, []Obstacle{Box{East: 0, North: -2.1, Bottom: 0, Top: 1, Width: 100, Depth: 0.2}}}
}

func TestShadeFallsOnTheRightCells(t *testing.T) {
	// At 45 degrees the shadow is as long as the wall is high: from 2 m south of the middle
	// to 1 m south. That is half of the lower row.
	noon := SunPosition{ApparentZenith: 45, Azimuth: 180}
	near := chimney()
	for name, test := range map[string]struct {
		change func(*Near)
		sun    SunPosition
		panel  Panel
		mean   float64
		dark   []int // modules in which all groups are dark
	}{
		"wall in the south":        {func(*Near) {}, noon, Panel{0, 180}, 0.75, []int{0, 1, 2, 3}},
		"seen from the north":      {func(*Near) {}, noon, Panel{0, 0}, 0.75, []int{4, 5, 6, 7}},
		"sun in the north":         {func(*Near) {}, SunPosition{ApparentZenith: 45, Azimuth: 0}, Panel{0, 180}, 1, nil},
		"modules that lie":         {func(n *Near) { n.Layout = Layout{Across: 2, Up: 4, Width: 2, Height: 1, Groups: 3} }, noon, Panel{0, 180}, 0.75, []int{0, 1}},
		"wall in front of the end": {func(n *Near) { n.Obstacles = []Obstacle{Box{-1.5, -2.1, 0, 1, 0.98, 0.2, 0}} }, noon, Panel{0, 180}, 15.0 / 16, []int{0}},
		"a tree lets light through": {func(n *Near) {
			n.Obstacles = []Obstacle{Post{0, 0, 1, 2, 50, 0.4}}
		}, noon, Panel{0, 180}, 0.4, []int{0, 1, 2, 3, 4, 5, 6, 7}},
	} {
		n := near
		test.change(&n)
		lit, mean := n.lit(test.sun, test.panel)
		if math.Abs(mean-test.mean) > 0.005 {
			t.Errorf("%s: %g of the light, not %g", name, mean, test.mean)
		}
		var dark []int
		for i := 0; i+2 < len(lit); i += 3 {
			if lit[i] < 1 && lit[i+1] < 1 && lit[i+2] < 1 {
				dark = append(dark, i/3)
			}
		}
		if len(dark) != len(test.dark) {
			t.Errorf("%s: modules %v are dark, not %v", name, dark, test.dark)
			continue
		}
		for i := range dark {
			if dark[i] != test.dark[i] {
				t.Errorf("%s: modules %v are dark, not %v", name, dark, test.dark)
			}
		}
	}
	// A thin pole in front of a module shades one of its groups, from the left.
	near.Obstacles = []Obstacle{Post{East: -1.83, North: -2.2, Bottom: 0, Top: 9, Radius: 0.1}}
	if lit, _ := near.lit(noon, Panel{0, 180}); lit[0] != 0 || lit[1] != 1 || lit[2] != 1 || lit[12] != 0 || lit[13] != 1 {
		t.Errorf("a pole shades %v", lit)
	}
}

func shadedRoof(t testing.TB) System {
	system := roof(t)
	system.Arrays[0].Source = Strings{Module: listedModules(t)[0].Module, Series: 12, Parallel: 2}
	system.Arrays[0].Near = Near{Layout{Across: 8, Up: 3, Width: 1.05, Height: 1.7, Groups: 3},
		[]Obstacle{Box{1, -1, -1, 1.8, 0.8, 0.8, 200}, Post{-6, -5, -4, 7, 2, 0.3}}}
	return system
}

func TestNearThingsTakePower(t *testing.T) {
	weather := madeUpWeather(400)
	run := func(change func(*Array)) []Output {
		system := shadedRoof(t)
		system.Albedo = 0 // a horizon also takes the sun from the ground, a near thing does not
		change(&system.Arrays[0])
		outputs, err := system.Run(weather)
		if err != nil {
			t.Fatal(err)
		}
		return outputs
	}
	free := run(func(a *Array) { a.Near = Near{} })
	far := run(func(a *Array) { a.Near.Obstacles = []Obstacle{Box{0, 9000, 0, 1, 1, 1, 0}} })
	some := run(func(*Array) {})
	// A thing around the whole array takes all direct light, like a high horizon.
	inside := run(func(a *Array) { a.Near.Obstacles = []Obstacle{Post{0, 0, -50, 50, 100, 0}} })
	hidden := run(func(a *Array) { a.Near, a.Horizon = Near{}, Horizon{{0, 90}} })
	rated := run(func(a *Array) { a.Source = Rated{Power: 9000} })
	partly, more := 0, 0
	for i := range free {
		if math.Abs(far[i].DC-free[i].DC) > 1e-12*free[i].DC {
			t.Fatalf("a thing far away changes %g W to %g W", free[i].DC, far[i].DC)
		}
		if math.Abs(inside[i].DC-hidden[i].DC) > 1e-6*free[i].DC || math.Abs(inside[i].Arrays[0].CellIrradiance-hidden[i].Arrays[0].CellIrradiance) > 1e-9 {
			t.Fatalf("%g W inside a thing, and %g W behind a horizon", inside[i].DC, hidden[i].DC)
		}
		if some[i].DC > free[i].DC*(1+1e-9) || some[i].DC < hidden[i].DC*(1-0.02) {
			t.Fatalf("%g W with some shade, %g W without, %g W with nothing but shade", some[i].DC, free[i].DC, hidden[i].DC)
		}
		if shaded := some[i].Arrays[0].Shaded; shaded > 0 && shaded < 1 && weather[i].Light.Direct > 100 {
			partly++
			lost := 1 - some[i].DC/free[i].DC
			even := 1 - rated[i].Arrays[0].CellIrradiance/free[i].Arrays[0].CellIrradiance
			if lost > even {
				more++
			}
			light := free[i].Arrays[0]
			if want := light.Irradiance.Direct * (1 - shaded); math.Abs(some[i].Arrays[0].Irradiance.Direct-want) > 1e-9 {
				t.Fatalf("%g W/m² direct light, not %g", some[i].Arrays[0].Irradiance.Direct, want)
			}
		}
	}
	if partly < 20 || more < partly*8/10 {
		t.Errorf("of %d moments with some shade, %d lose more than the share of the light", partly, more)
	}
}

func TestSunTrackerFacesTheSun(t *testing.T) {
	random := rand.New(rand.NewPCG(7, 8))
	tracker := SunTracker{MaxTilt: 75}
	for range 1000 {
		sun := SunPosition{ApparentZenith: 120 * random.Float64(), Azimuth: 360 * random.Float64()}
		panel := tracker.Toward(sun, Rows{}).Panel
		angle, want := panel.AngleOfIncidence(sun), math.Max(sun.ApparentZenith-75, 0)
		switch {
		case sun.ApparentZenith > 90 && panel.Tilt != 0:
			t.Errorf("at night it stands at %g degrees", panel.Tilt)
		case sun.ApparentZenith <= 90 && math.Abs(angle-want) > 1e-5:
			t.Errorf("%g degrees to the sun at %+v, not %g", angle, sun, want)
		}
	}
}

func TestSunTrackerShadeByRays(t *testing.T) {
	random := rand.New(rand.NewPCG(9, 10))
	c := compare(t)
	shadow := 0
	for range 150 {
		width := 2 + 8*random.Float64()
		tracker := SunTracker{MaxTilt: 60 + 30*random.Float64(), Width: width, Height: 1 + 5*random.Float64(),
			East: width * (1 + 1.5*random.Float64()), North: width * (1 + 1.5*random.Float64())}
		if err := tracker.Validate(); err != nil {
			t.Fatal(err)
		}
		sun := SunPosition{ApparentZenith: 50 + 35*random.Float64(), Azimuth: 360 * random.Float64()}
		stand := tracker.Toward(sun, Rows{})
		// Every tracker as a plane with an edge, met by the light from many points.
		z, a := stand.Panel.Tilt*radian, stand.Panel.Azimuth*radian
		s := [3]float64{math.Sin(sun.ApparentZenith*radian) * math.Sin(sun.Azimuth*radian), math.Sin(sun.ApparentZenith*radian) * math.Cos(sun.Azimuth*radian), math.Cos(sun.ApparentZenith * radian)}
		const n = 40
		// The trackers that light can meet before it is higher than all of them.
		var others [][2]float64
		reach := (tracker.Height+0.01)*math.Tan(sun.ApparentZenith*radian) + tracker.Width + tracker.Height
		for k := range 201 * 201 {
			e, m := float64(k%201-100)*tracker.East, float64(k/201-100)*tracker.North
			if away := math.Hypot(e, m); away > 0 && away < reach {
				others = append(others, [2]float64{e, m})
			}
		}
		// The front of all of them.
		front := [3]float64{math.Sin(z) * math.Sin(a), math.Sin(z) * math.Cos(a), math.Cos(z)}
		hidden := 0
		for i := range n * n {
			x, y := ((float64(i%n)+0.5)/n-0.5)*tracker.Width, ((float64(i/n)+0.5)/n-0.5)*tracker.Height
			// To the left along the ground, and up along the slope.
			p := [3]float64{x*math.Cos(a) - y*math.Cos(z)*math.Sin(a), -x*math.Sin(a) - y*math.Cos(z)*math.Cos(a), y * math.Sin(z)}
			for _, other := range others {
				e, m := other[0], other[1]
				way := ((e-p[0])*front[0] + (m-p[1])*front[1] - p[2]*front[2]) / (s[0]*front[0] + s[1]*front[1] + s[2]*front[2])
				if way <= 1e-9 {
					continue
				}
				q := [3]float64{p[0] + way*s[0] - e, p[1] + way*s[1] - m, p[2] + way*s[2]}
				along, height := q[0]*math.Cos(a)-q[1]*math.Sin(a), q[2]/math.Sin(z)
				if math.Abs(along) < tracker.Width/2 && math.Abs(height) < tracker.Height/2 {
					hidden++
					break
				}
			}
		}
		want := float64(hidden) / (n * n)
		if want > 0.02 && want < 0.98 {
			shadow++
		}
		c.near("shaded share", tracker.Shaded(sun, stand), want, 0.03, row{"zenith": sun.ApparentZenith, "azimuth": sun.Azimuth, "width": tracker.Width,
			"height": tracker.Height, "east": tracker.East, "north": tracker.North, "most": tracker.MaxTilt})
	}
	if shadow < 40 {
		t.Errorf("only %d positions with some shade", shadow)
	}
}

func fieldOfTrackers() System {
	return System{Place: Place{37.4, -6, 10}, Albedo: 0.2, Sky: Perez, Inverter: PVWattsInverter(20000), Arrays: []Array{{
		Mount: SunTracker{MaxTilt: 80, Width: 10, Height: 5, East: 20, North: 15}, Source: Rated{Power: 10000, Temperature: -0.0035},
		Cover: PlainGlass(), Heating: OpenRackGlassPolymer()}}}
}

func TestSunTrackerCollectsMore(t *testing.T) {
	day := func(mount Mount) float64 {
		system := fieldOfTrackers()
		system.Arrays[0].Mount = mount
		outputs, err := system.Run(madeUpWeather(600))
		if err != nil {
			t.Fatal(err)
		}
		sum := 0.0
		for _, out := range outputs {
			sum += out.DC
		}
		return sum
	}
	fixed, one, two := day(Panel{30, 180}), day(Tracker{AxisAzimuth: 180, MaxAngle: 60}), day(SunTracker{MaxTilt: 80})
	field := day(fieldOfTrackers().Arrays[0].Mount)
	if !(fixed < one && one < two && field < two && field > 0.8*two) {
		t.Errorf("fixed %g, one axis %g, two axes %g, in a field %g", fixed, one, two, field)
	}
}

func TestNearRefusesWrongValues(t *testing.T) {
	for want, change := range map[string]func(*Array){
		"needs a fixed panel":               func(a *Array) { a.Mount = SunTracker{MaxTilt: 80} },
		"has 21 modules and the strings 24": func(a *Array) { a.Near.Layout.Across = 7 },
		"cell groups of a module":           func(a *Array) { a.Near.Layout.Groups = 0 },
		"obstacle 1 is missing":             func(a *Array) { a.Near.Obstacles[1] = nil },
		"ends below its bottom":             func(a *Array) { a.Near.Obstacles[0] = Box{Width: 1, Depth: 1, Bottom: 2, Top: 1} },
		"radius of a post":                  func(a *Array) { a.Near.Obstacles[0] = Post{Top: 1} },
		"instead of rows":                   func(a *Array) { a.Near, a.Mount, a.Rows = Near{}, SunTracker{MaxTilt: 80}, Rows{Cover: 0.4} },
		"a field of trackers needs": func(a *Array) {
			a.Near, a.Mount = Near{}, SunTracker{MaxTilt: 80, Width: 5, Height: 3, East: 4, North: 9}
		},
		"largest tilt": func(a *Array) { a.Near, a.Mount = Near{}, SunTracker{MaxTilt: 100} },
		"resistance of the cables": func(a *Array) {
			s := a.Source.(Strings)
			s.Cable = -1
			a.Source = s
		},
	} {
		system := shadedRoof(t)
		change(&system.Arrays[0])
		if _, err := system.Run(nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}

func BenchmarkPartialShade(b *testing.B) {
	system, weather := shadedRoof(b), madeUpWeather(500)
	for b.Loop() {
		if _, err := system.Run(weather); err != nil {
			b.Fatal(err)
		}
	}
}
