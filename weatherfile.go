package solarpv

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

// WeatherFile is the content of a weather file, usually a typical year. Its months can
// come from different years, see [WeatherFile.InYear].
type WeatherFile struct {
	Name  string // of the place, when the file has one
	Place Place
	// Weather has the time at which the sun stood right for the light: the middle of each
	// hour, or the moment that the file gives. Without a value for the water in the air, it
	// is estimated from the humidity.
	Weather   []Weather
	Rain      []float64 // mm in each step, 0 when not known
	SnowDepth []float64 // cm at each step, -1 when not known
}

// InYear gives all moments the same year, so that they are in order. A 29th of February
// is left out when the year has none.
func (f WeatherFile) InYear(year int) WeatherFile {
	out := f
	out.Weather, out.Rain, out.SnowDepth = nil, nil, nil
	for i, w := range f.Weather {
		month, day := w.Time.Month(), w.Time.Day()
		hour, minute, second := w.Time.Clock()
		w.Time = time.Date(year, month, day, hour, minute, second, w.Time.Nanosecond(), w.Time.Location())
		if w.Time.Month() != month {
			continue
		}
		out.Weather = append(out.Weather, w)
		out.Rain, out.SnowDepth = append(out.Rain, f.Rain[i]), append(out.SnowDepth, f.SnowDepth[i])
	}
	return out
}

// weatherReader reads a weather file line by line and keeps the first mistake.
type weatherReader struct {
	kind   string
	csv    *csv.Reader
	fields []string
	err    error
}

func readWeather(kind string, from io.Reader) *weatherReader {
	reader := csv.NewReader(from)
	reader.FieldsPerRecord, reader.LazyQuotes, reader.ReuseRecord = -1, true, true
	return &weatherReader{kind: kind, csv: reader}
}

// next goes to the next line that is not empty. It says false at the end.
func (r *weatherReader) next() bool {
	if r.err != nil {
		return false
	}
	fields, err := r.csv.Read()
	if errors.Is(err, io.EOF) {
		return false
	}
	r.fields = fields
	r.fail(err)
	return err == nil
}

func (r *weatherReader) fail(err error) {
	if err != nil && r.err == nil {
		line := 0
		if len(r.fields) > 0 {
			line, _ = r.csv.FieldPos(0)
		}
		r.err = fmt.Errorf("%s file, line %d: %w", r.kind, line, err)
	}
}

func (r *weatherReader) text(i int) string {
	if i < 0 || i >= len(r.fields) {
		r.fail(fmt.Errorf("there is no column %d", i+1))
		return ""
	}
	return strings.TrimSpace(r.fields[i])
}

func (r *weatherReader) number(i int) float64 {
	value, err := strconv.ParseFloat(r.text(i), 64)
	r.fail(err)
	return value
}

// known is a number, or the other value when it is not from low to high. Files write
// numbers like 999 or -9900 for a value that is missing.
func (r *weatherReader) known(i int, low, high, other float64) float64 {
	if value := r.number(i); value >= low && value <= high {
		return value
	}
	return other
}

// needed is a number that must not be missing.
func (r *weatherReader) needed(what string, i int, low, high float64) float64 {
	value := r.known(i, low, high, math.NaN())
	if math.IsNaN(value) {
		r.fail(fmt.Errorf("no %s", what))
	}
	return value
}

func (r *weatherReader) light(global, direct, diffuse int) Sunlight {
	return Sunlight{Global: r.needed("global irradiance", global, 0, 2000), Direct: r.needed("direct irradiance", direct, 0, 2000),
		Diffuse: r.needed("diffuse irradiance", diffuse, 0, 2000)}
}

// moisture is the water in the air above the place in cm. Without a value, it comes from
// the relative humidity, and stays 0 when that is missing too.
func (r *weatherReader) moisture(water, air float64, humidity int) float64 {
	if water > 0 {
		return water
	}
	if relative := r.known(humidity, 0.1, 110, 0); relative > 0 {
		return WaterFromHumidity(air, math.Min(relative, 100))
	}
	return 0
}

func (r *weatherReader) zone(hours float64) *time.Location {
	return time.FixedZone(fmt.Sprintf("UTC%+g", hours), int(math.Round(hours*3600)))
}

func (r *weatherReader) done(file WeatherFile) (WeatherFile, error) {
	if r.err == nil && len(file.Weather) == 0 {
		r.err = fmt.Errorf("%s file: there is no weather in it", r.kind)
	}
	if r.err != nil {
		return WeatherFile{}, r.err
	}
	return file, nil
}

// ReadEPW reads an EnergyPlus weather file.
//
// The files of PVGIS have the light at one moment of each hour, and can name a time zone
// while their hours are in universal time. For those, the zone that fits the sun counts.
func ReadEPW(from io.Reader) (WeatherFile, error) {
	r := readWeather("EPW", from)
	file, zone, perHour := WeatherFile{}, time.UTC, 1.0
	moment := math.NaN() // h from the end of each hour, when the file gives it
	for r.next() {
		switch first := strings.ToUpper(r.text(0)); {
		case first == "LOCATION":
			file.Name = strings.ToValidUTF8(r.text(1), "?")
			file.Place = Place{Latitude: r.number(6), Longitude: r.number(7), Altitude: r.number(9)}
			zone = r.zone(r.number(8))
		case first == "DATA PERIODS":
			perHour = r.needed("number of records in an hour", 2, 1, 60)
		case strings.HasPrefix(first, "COMMENTS"):
			// PVGIS gives the light at one moment of each hour, and names it here.
			for _, field := range r.fields {
				if _, after, found := strings.Cut(field, "Irradiance Time Offset (h):"); found {
					offset, err := strconv.ParseFloat(strings.TrimSpace(after), 64)
					r.fail(err)
					moment = offset
				}
			}
		case first != "" && first[0] >= '0' && first[0] <= '9':
			start := time.Date(int(r.number(0)), time.Month(int(r.number(1))), int(r.number(2)), int(r.number(3))-1, 0, 0, 0, zone)
			hours := 0.5
			if perHour > 1 {
				hours = r.number(4)/60 - 0.5/perHour
			}
			if !math.IsNaN(moment) {
				hours = 1 + moment
			}
			w := Weather{Time: start.Add(time.Duration(hours * float64(time.Hour))).Round(time.Second), Light: r.light(13, 14, 15),
				Air: r.needed("air temperature", 6, -90, 70), Wind: r.needed("wind", 21, 0, 90), Infrared: r.known(12, 1, 1000, 0), Albedo: r.known(32, 0, 1, 0)}
			w.Water = r.moisture(r.known(28, 0.1, 200, 0)/10, w.Air, 8) // the file has mm
			file.Weather = append(file.Weather, w)
			file.Rain = append(file.Rain, r.known(33, 0, 998, 0))
			file.SnowDepth = append(file.SnowDepth, r.known(30, 0, 998, -1))
		}
	}
	if !math.IsNaN(moment) {
		_, seconds := time.Now().In(zone).Zone()
		if shift := time.Duration(seconds) * time.Second; file.fits(shift) > file.fits(0) {
			for i := range file.Weather {
				file.Weather[i].Time = file.Weather[i].Time.Add(shift).UTC()
			}
		}
	}
	return r.done(file)
}

// fits says how well the light goes with the height of the sun, when all times move.
func (f WeatherFile) fits(shift time.Duration) float64 {
	both, sun := 0.0, 0.0
	for _, w := range f.Weather {
		height := math.Max(sind(SunAt(w.Time.Add(shift), f.Place, Air{}).Elevation), 0)
		both += w.Light.Global * height
		sun += height * height
	}
	return both / math.Sqrt(sun)
}

// ReadTMY3 reads a file of the third set of typical years of NREL. Its hours are named by
// their end.
func ReadTMY3(from io.Reader) (WeatherFile, error) {
	r := readWeather("TMY3", from)
	if !r.next() {
		return r.done(WeatherFile{})
	}
	file := WeatherFile{Name: strings.ToValidUTF8(r.text(1), "?"), Place: Place{Latitude: r.number(4), Longitude: r.number(5), Altitude: r.number(6)}}
	zone := r.zone(r.number(3))
	column := map[string]int{}
	if r.next() {
		for i, name := range r.fields {
			column[strings.TrimSpace(name)] = i
		}
	}
	at := func(name string) int {
		i, found := column[name]
		if !found {
			r.fail(fmt.Errorf("there is no column %q", name))
		}
		return i
	}
	date, clock := at("Date (MM/DD/YYYY)"), at("Time (HH:MM)")
	global, direct, diffuse := at("GHI (W/m^2)"), at("DNI (W/m^2)"), at("DHI (W/m^2)")
	air, wind, humidity, water := at("Dry-bulb (C)"), at("Wspd (m/s)"), at("RHum (%)"), at("Pwat (cm)")
	albedo, rain := at("Alb (unitless)"), at("Lprecip depth (mm)")
	for r.next() {
		day, err := time.ParseInLocation("01/02/2006", r.text(date), zone)
		r.fail(err)
		var hour, minute int
		_, err = fmt.Sscanf(r.text(clock), "%d:%d", &hour, &minute)
		r.fail(err)
		w := Weather{Time: day.Add(time.Duration(hour)*time.Hour + time.Duration(minute-30)*time.Minute), Light: r.light(global, direct, diffuse),
			Air: r.needed("air temperature", air, -90, 70), Wind: r.needed("wind", wind, 0, 90), Albedo: r.known(albedo, 0, 1, 0)}
		w.Water = r.moisture(r.known(water, 0.01, 20, 0), w.Air, humidity)
		file.Weather = append(file.Weather, w)
		file.Rain = append(file.Rain, r.known(rain, 0, 998, 0))
		file.SnowDepth = append(file.SnowDepth, -1)
	}
	return r.done(file)
}

// ReadPVGIS reads the CSV file of a typical year from PVGIS, the tool of the European
// Commission. It has the light at one moment of each hour, in universal time.
func ReadPVGIS(from io.Reader) (WeatherFile, error) {
	r := readWeather("PVGIS", from)
	var file WeatherFile
	var offset float64 // h after the time in the file at which the light was measured
	column := map[string]int{}
	for r.next() {
		name, value, _ := strings.Cut(r.text(0), ":")
		number := func() float64 {
			got, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
			r.fail(err)
			return got
		}
		switch {
		case name == "Latitude (decimal degrees)":
			file.Place.Latitude = number()
		case name == "Longitude (decimal degrees)":
			file.Place.Longitude = number()
		case name == "Elevation (m)":
			file.Place.Altitude = number()
		case name == "Irradiance Time Offset (h)":
			offset = number()
		case name == "time(UTC)":
			for i, field := range r.fields {
				column[strings.TrimSpace(field)] = i
			}
			for _, needed := range []string{"T2m", "RH", "G(h)", "Gb(n)", "Gd(h)", "IR(h)", "WS10m"} {
				if _, found := column[needed]; !found {
					r.fail(fmt.Errorf("there is no column %q", needed))
				}
			}
		case len(column) > 0 && len(name) == 8 && len(r.fields) >= len(column):
			at, err := time.Parse("20060102:1504", r.text(0))
			r.fail(err)
			w := Weather{Time: at.Add(time.Duration(offset * float64(time.Hour))).Round(time.Second), Light: r.light(column["G(h)"], column["Gb(n)"], column["Gd(h)"]),
				Air: r.needed("air temperature", column["T2m"], -90, 70), Wind: r.needed("wind", column["WS10m"], 0, 90), Infrared: r.known(column["IR(h)"], 1, 1000, 0)}
			w.Water = r.moisture(0, w.Air, column["RH"])
			file.Weather = append(file.Weather, w)
			file.Rain, file.SnowDepth = append(file.Rain, 0), append(file.SnowDepth, -1)
		}
	}
	return r.done(file)
}
