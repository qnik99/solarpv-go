package solarpv

import (
	"math"
	"strings"
	"testing"
	"time"
)

func (r row) sun() SunPosition {
	return SunPosition{Zenith: r["zenith"], ApparentZenith: r["zenith"], Elevation: 90 - r["zenith"],
		ApparentElevation: 90 - r["zenith"], Azimuth: r["sun_azimuth"]}
}

func TestTrackerMatchesPvlib(t *testing.T) {
	c := compare(t)
	for _, r := range reference(t, "tracker") {
		tracker := Tracker{r["axis_tilt"], r["axis_azimuth"], r["max"], r["back"] == 1}
		rows := Rows{Cover: r["cover"], Slope: r["slope"]}
		stand := tracker.Toward(r.sun(), rows)
		if r["zenith"] > 90 { // pvlib gives no answer at night
			if stand.Rotation != 0 || math.Abs(stand.Panel.Tilt-math.Abs(r["axis_tilt"])) > 1e-9 {
				t.Errorf("not flat at night: %+v", stand)
			}
			continue
		}
		c.near("rotation", stand.Rotation, r["rotation"], 1e-6, r)
		c.near("tilt", stand.Panel.Tilt, r["tilt"], 1e-6, r)
		if r["tilt"] > 1e-4 { // a flat panel has no direction
			c.near("azimuth", math.Remainder(stand.Panel.Azimuth-r["azimuth"], 360), 0, 1e-6, r)
		}
		c.near("cosine of the incidence", stand.Panel.Facing(r.sun()), cosd(r["aoi"]), 1e-9, r)
	}
}

func TestRowsMatchPvlib(t *testing.T) {
	c := compare(t)
	for _, r := range reference(t, "rows") {
		stand := Stand{AxisTilt: r["axis_tilt"], AxisAzimuth: r["axis_azimuth"], Rotation: r["rotation"]}
		rows := Rows{Cover: r["cover"], Slope: r["slope"], BlocksUp: int(r["up"]), BlocksBeside: int(r["beside"])}
		shaded := rows.Shaded(r.sun(), stand)
		c.near("shaded share", shaded, r["shaded"], 1e-8, r)
		c.near("loss with blocks", 1-(1-shaded)*(1-rows.Blocked(shaded)), r["loss"], 1e-8, r)

		rows.Slope = 0
		tilt := rows.tilt(stand)
		c.near("view of the sky", rows.skyView(tilt), r["row_sky"], 1e-9, r)
		c.near("view of the ground", rows.skyView(180-tilt), r["row_ground"], 1e-3, r) // pvlib is not exact here
		// The light on the ground, once with the light of the sky and once with the sun.
		c.near("sky over the ground", rows.groundLight(r.sun(), stand, Sunlight{Global: 1, Diffuse: 1}, false), r["ground_sky"], 1e-6, r)
		if math.Abs(sunAcross(r.sun(), stand.AxisTilt, stand.AxisAzimuth)) < 85 { // pvlib stops there
			c.near("sun on the ground", rows.groundLight(r.sun(), stand, Sunlight{Global: 1}, false), r["ground_sun"], 1e-9, r)
		}
	}
}

func TestGroundMatchesPvlib(t *testing.T) {
	c := compare(t)
	for _, r := range reference(t, "ground") {
		axisTilt, slope := Ground{r["tilt"], r["azimuth"]}.Along(r["axis"])
		c.near("tilt of the axis", axisTilt, r["axis_tilt"], 1e-9, r)
		c.near("slope across", slope, r["slope"], 1e-9, r)
	}
}

func fields() (tracker, rows System) {
	base := func(a Array) System {
		a.Source, a.Cover, a.Heating = Rated{Power: 100000, Temperature: -0.0035}, PlainGlass(), OpenRackGlassGlass()
		return System{Place: Place{38.7, -4.1, 600}, Albedo: 0.25, Sky: Perez, Arrays: []Array{a}, Losses: PVWattsLosses(), Inverter: PVWattsInverter(90000)}
	}
	// pvlib's ModelChain knows no rows. With backtracking there is no shade on direct
	// light, but the rows still hide a part of the sky and the ground, which is tested
	// with the fixed panels.
	return base(Array{Mount: unshaded{Tracker{0, 180, 55, true}, Rows{Cover: 0.4}}}),
		base(Array{Mount: Panel{30, 180}, Rows: Rows{Cover: 0.6, BlocksUp: 2, BlocksBeside: 3}})
}

// unshaded turns back for rows that the array does not have.
type unshaded struct {
	Tracker
	rows Rows
}

func (u unshaded) Toward(sun SunPosition, _ Rows) Stand { return u.Tracker.Toward(sun, u.rows) }

func TestFieldsMatchPvlib(t *testing.T) {
	c := compare(t)
	reference := reference(t, "field")
	weather := make([]Weather, len(reference))
	for i, r := range reference {
		weather[i] = Weather{Time: r.time(), Light: Sunlight{r["ghi"], r["dni"], r["dhi"]}, Air: r["temp_air"], Wind: r["wind_speed"]}
	}
	tracker, rows := fields()
	turning, err := tracker.Run(weather)
	if err != nil {
		t.Fatal(err)
	}
	fixed, err := rows.Run(weather)
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range reference {
		c.near("tilt of the tracker", turning[i].Arrays[0].Panel.Tilt, r["tracker_tilt"], 1e-6, r)
		c.near("DC with a tracker", turning[i].DC, r["tracker_dc"], 1e-5, r)
		c.near("AC with a tracker", turning[i].AC, r["tracker_ac"], 1e-5, r)
		if r["dni"] > 0 {
			c.near("shaded share", fixed[i].Arrays[0].Shaded, r["shaded"], 1e-8, r)
		}
		c.near("DC of rows", fixed[i].DC, r["rows_dc"], 1e-5, r)
		c.near("AC of rows", fixed[i].AC, r["rows_ac"], 1e-5, r)
	}
}

// Without pvlib: a tracker that turns back is in the light completely, just so.
func TestBacktrackingLeavesNoShade(t *testing.T) {
	turnedBack := 0
	for _, slope := range []float64{-10, 0, 7} {
		rows := Rows{Cover: 0.45, Slope: slope, BlocksUp: 1}
		for minute := 0; minute < 24*60; minute += 7 {
			sun := SunAt(time.Date(2027, 4, 10, 0, minute, 0, 0, time.UTC), Place{38.7, -4.1, 600}, AirAt(600, 15))
			tracker := Tracker{AxisAzimuth: 180, MaxAngle: 90, Backtrack: true}
			stand := tracker.Toward(sun, rows)
			if stand.Panel.Facing(sun) <= 0 || sun.ApparentZenith > 89 ||
				cosd(sunAcross(sun, 0, 180)-slope) <= 0 { // the sun is behind the sloping ground itself
				continue
			}
			if shaded := rows.Shaded(sun, stand); shaded != 0 || rows.Blocked(shaded) != 0 {
				t.Errorf("slope %g, minute %d: %g of the row in the shade", slope, minute, shaded)
			}
			tracker.Backtrack = false
			if straight := tracker.Toward(sun, rows); straight.Rotation != stand.Rotation {
				turnedBack++
				if rows.Shaded(sun, straight) == 0 {
					t.Errorf("slope %g, minute %d: turned back without need", slope, minute)
				}
			}
		}
	}
	if turnedBack < 100 {
		t.Errorf("turned back only %d times", turnedBack)
	}
}

// Without pvlib: the shade by rays from many points of a row, in two dimensions.
func TestShadeByRays(t *testing.T) {
	for _, r := range reference(t, "rows") {
		stand := Stand{AxisTilt: r["axis_tilt"], AxisAzimuth: r["axis_azimuth"], Rotation: r["rotation"]}
		rows := Rows{Cover: r["cover"], Slope: r["slope"]}
		angle := sunAcross(r.sun(), stand.AxisTilt, stand.AxisAzimuth)
		// Leave out the sun behind the panels or behind the ground, where no direct
		// light comes at all.
		if cosd(stand.Rotation-angle) < 0.05 || cosd(angle-rows.Slope) < 0.05 {
			continue
		}
		right, up := sind(angle), cosd(angle) // toward the sun
		side := math.Copysign(1, sind(angle-rows.Slope))
		x, y := side/rows.Cover, -side/rows.Cover*math.Tan(rows.Slope*radian) // the middle of the next row
		const points = 2000
		hit := 0
		for i := range points {
			at := (float64(i)+0.5)/points - 0.5 // on the row, in widths
			px, py := at*cosd(stand.Rotation), -at*sind(stand.Rotation)
			// Where the ray meets the line of the next row, in widths from its middle.
			dx, dy := x-px, y-py
			wx, wy := cosd(stand.Rotation), -sind(stand.Rotation)
			if meet := (right*dy - up*dx) / (up*wx - right*wy); math.Abs(meet) <= 0.5 {
				hit++
			}
		}
		if got := rows.Shaded(r.sun(), stand); math.Abs(got-float64(hit)/points) > 2.0/points {
			t.Errorf("shaded %g, by rays %g, for %v", got, float64(hit)/points, r)
		}
	}
}

// Without pvlib: the view of the sky by rays, for flat and for sloping ground. The
// numbers of rays in a direction follow the cosine, as even light does.
func TestSkyByRays(t *testing.T) {
	for _, rows := range []Rows{{Cover: 0.3}, {Cover: 0.6}, {Cover: 0.5, Slope: 8}, {Cover: 0.5, Slope: -12}} {
		for _, tilt := range []float64{5, 30, 75, 90, 150} {
			const points, angles = 300, 1000
			distance, free := 1/(rows.Cover*cosd(rows.Slope)), 0
			for i := range points {
				at := (float64(i) + 0.5) / points // on the row, from its lower edge
				for j := range angles {
					angle := math.Asin(2*(float64(j)+0.5)/angles-1) / radian // from the normal of the panel
					// The panel faces +x. The next row starts at x = distance.
					right, up := sind(tilt+angle), cosd(tilt+angle)
					if up <= 0 {
						continue // to the ground
					}
					fromX, fromY := distance+at*cosd(tilt), -at*sind(tilt)
					// The ray meets the line of the next row at this place on that row.
					meets := (fromX*up - fromY*right) / (right*sind(tilt) + up*cosd(tilt))
					away := (fromX*sind(tilt) + fromY*cosd(tilt)) / (right*sind(tilt) + up*cosd(tilt))
					if !(away > 0 && meets >= 0 && meets <= 1) {
						free++
					}
				}
			}
			if got, want := rows.skyView(tilt), float64(free)/(points*angles); math.Abs(got-want) > 0.002 {
				t.Errorf("%+v at %g degrees sees %.4f of the sky, by rays %.4f", rows, tilt, got, want)
			}
		}
	}
}

// Without pvlib: the light on the ground by rays from many points between two rows.
// Everything is seen from the ground, so a slope only moves the angles.
func TestGroundByRays(t *testing.T) {
	for _, c := range []struct {
		rows     Rows
		rotation float64
		sun      float64 // degrees from straight up, to the right
	}{
		{Rows{Cover: 0.4}, 30, 40}, {Rows{Cover: 0.4}, 30, -55}, {Rows{Cover: 0.5, Slope: 15}, 35, 50},
		{Rows{Cover: 0.5, Slope: -15}, 35, 50}, {Rows{Cover: 0.3, Slope: 20}, 0, -30}, {Rows{Cover: 0.6, Slope: -10}, -40, 10},
	} {
		const height, points = 0.8, 400 // of the middle of the panels, in widths
		distance := 1 / (c.rows.Cover * cosd(c.rows.Slope))
		wx, wy := cosd(c.rotation-c.rows.Slope), -sind(c.rotation-c.rows.Slope) // along the width of a row
		free := func(x, angle float64) bool {
			right, up := sind(angle), cosd(angle)
			for k := -60; k <= 60; k++ {
				dx, dy := float64(k)*distance-x, height
				if math.Abs((right*dy-up*dx)/(up*wx-right*wy)) <= 0.5 {
					return false
				}
			}
			return true
		}
		lit, open := 0, 0
		for i := range points {
			x := (float64(i) + 0.5) / points * distance
			if free(x, c.sun-c.rows.Slope) {
				lit++
			}
			for j := range points { // the numbers follow the cosine
				if free(x, math.Asin(2*(float64(j)+0.5)/points-1)/radian) {
					open++
				}
			}
		}
		stand := Stand{AxisAzimuth: 180, Rotation: c.rotation}
		sun := SunPosition{ApparentZenith: math.Abs(c.sun), Azimuth: 180 + math.Copysign(90, c.sun)}
		if got, want := c.rows.groundLight(sun, stand, Sunlight{Global: 1}, false), float64(lit)/points; math.Abs(got-want) > 0.005 {
			t.Errorf("%+v: the sun reaches %.4f of the ground, by rays %.4f", c, got, want)
		}
		if got, want := c.rows.groundLight(sun, stand, Sunlight{Global: 1, Diffuse: 1}, false), float64(open)/(points*points); math.Abs(got-want) > 0.005 {
			t.Errorf("%+v: the ground sees %.4f of the sky, by rays %.4f", c, got, want)
		}
	}
}

func TestHorizon(t *testing.T) {
	hills := Horizon{{45, 10}, {135, 20}, {315, 4}}
	for azimuth, want := range map[float64]float64{45: 10, 90: 15, 135: 20, 225: 12, 315: 4, 0: 7, 360: 7, 44.9: 10 - 6*0.1/90} {
		if got := hills.Elevation(azimuth); math.Abs(got-want) > 1e-9 {
			t.Errorf("elevation at %g is %g, not %g", azimuth, got, want)
		}
	}
	if (Horizon{{200, 5}}).Elevation(10) != 5 || (Horizon{}).Elevation(10) != 0 || (Horizon{}).Hides(SunPosition{ApparentElevation: -1}) {
		t.Error("a horizon of one point or none")
	}

	_, system := fields()
	system.Arrays[0].Rows = Rows{}
	weather := madeUpWeather(300)
	open, err := system.Run(weather)
	if err != nil {
		t.Fatal(err)
	}
	system.Arrays[0].Horizon = Horizon{{0, 25}}
	hidden, err := system.Run(weather)
	if err != nil {
		t.Fatal(err)
	}
	low, high := 0, 0
	for i := range open {
		before, after := open[i].Arrays[0], hidden[i].Arrays[0]
		if open[i].Sun.ApparentElevation >= 25 {
			high++
			if before != after {
				t.Errorf("the horizon changes a high sun: %+v, %+v", before, after)
			}
		} else if weather[i].Light.Direct > 0 && before.Irradiance.Direct > 0 {
			low++
			if after.Irradiance.Direct != 0 || after.Shaded != 1 || after.Irradiance.Sky > before.Irradiance.Sky ||
				!(after.Irradiance.Ground > 0 && after.Irradiance.Ground < before.Irradiance.Ground) {
				t.Errorf("light from behind the horizon: %+v, before %+v", after, before)
			}
		}
	}
	if low < 5 || high < 5 {
		t.Errorf("%d moments with a low sun, %d with a high sun", low, high)
	}
}

func TestMountsRefuseWrongValues(t *testing.T) {
	for want, change := range map[string]func(*Array){
		"no mount":                       func(a *Array) { a.Mount = nil },
		"tilt of the axis":               func(a *Array) { a.Mount = Tracker{AxisTilt: 95, MaxAngle: 60} },
		"largest angle":                  func(a *Array) { a.Mount = Tracker{MaxAngle: math.NaN()} },
		"cover of the ground":            func(a *Array) { a.Rows.Cover = 40 },
		"slope across the rows":          func(a *Array) { a.Rows.Slope = math.Inf(1) },
		"blocks above each other":        func(a *Array) { a.Rows.BlocksUp = -1 },
		"blocks beside each other":       func(a *Array) { a.Rows.BlocksBeside = -1 },
		"does not come after 90":         func(a *Array) { a.Horizon = Horizon{{90, 5}, {90, 6}} },
		"elevation of the horizon is -2": func(a *Array) { a.Horizon = Horizon{{90, -2}} },
		"both 0 and 360":                 func(a *Array) { a.Horizon = Horizon{{0, 5}, {360, 5}} },
	} {
		_, system := fields()
		change(&system.Arrays[0])
		if _, err := system.Run(nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}
