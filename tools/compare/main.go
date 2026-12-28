// Command compare times this package for compare.py, which does the same with pvlib.
//
// It reads a table of inputs, does one calculation for each line that it receives, and
// answers with the seconds and the sum of the results, or with all results. With one
// worker it starts no goroutines.
package main

import (
	"bufio"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/qnik99/solarpv-go"
)

func main() {
	log.SetFlags(0)
	if len(os.Args) != 6 {
		log.Fatal("use: compare table.csv modules.csv inverters.csv inverter workers")
	}
	table := read(os.Args[1], readTable)
	modules := read(os.Args[2], solarpv.ReadCECModules)
	inverter := read(os.Args[3], solarpv.ReadCECInverters)[number(os.Args[4])].Inverter
	workers := number(os.Args[5])
	weather, times := table.weather()
	place := solarpv.Place{Latitude: 52.23, Longitude: 21.01, Altitude: 110}
	n := len(weather)
	all := systems(place, modules[0].Module, inverter)

	fmt.Println("ready")
	calculate := func(name, sheets string) []float64 {
		switch name {
		case "sun":
			return each(n, 2, workers, func(i int, out []float64) {
				sun := solarpv.SunAt(times[i], place, solarpv.AirAt(place.Altitude, weather[i].Air))
				out[0], out[1] = sun.ApparentElevation, sun.Azimuth
			})
		case "light":
			panel := solarpv.Panel{Tilt: 30, Azimuth: 200}
			zenith, azimuth, extra := table["zenith"], table["azimuth"], table["extra"]
			return each(n, 1, workers, func(i int, out []float64) {
				sun := solarpv.SunPosition{ApparentZenith: zenith[i], Azimuth: azimuth[i]}
				out[0] = panel.Irradiance(sun, weather[i].Light, extra[i], 0.2, solarpv.Perez).Total()
			})
		case "tracker":
			mount, rows := solarpv.Tracker{AxisAzimuth: 180, MaxAngle: 60, Backtrack: true}, solarpv.Rows{Cover: 0.4}
			zenith, azimuth := table["zenith"], table["azimuth"]
			return each(n, 2, workers, func(i int, out []float64) {
				sun := solarpv.SunPosition{ApparentZenith: zenith[i], Azimuth: azimuth[i]}
				panel := mount.Toward(sun, rows).Panel
				angle := panel.AngleOfIncidence(sun)
				if zenith[i] <= 90 { // pvlib gives nothing at night
					out[0], out[1] = panel.Tilt, angle
				}
			})
		case "diode":
			module, light, cell := modules[0].Module, table["light"], table["cell"]
			return each(n, 2, workers, func(i int, out []float64) {
				best := module.At(light[i], cell[i]).MaxPower()
				out[0], out[1] = best.Power(), best.Voltage
			})
		case "fit":
			chosen := strings.Fields(sheets)
			return each(len(chosen), 5, workers, func(i int, out []float64) {
				module, err := solarpv.FitDatasheet(modules[number(chosen[i])].Datasheet)
				if err != nil {
					log.Fatal(err)
				}
				out[0], out[1], out[2], out[3], out[4] = module.Light, module.Saturation, module.Series, module.Shunt, module.Thermal
			})
		}
		system, known := all[strings.TrimSuffix(name, "-short")]
		if !known {
			log.Fatalf("there is no calculation %q", name)
		}
		outputs, err := system.RunParallel(context.Background(), weather, workers)
		if err != nil {
			log.Fatal(err)
		}
		values := make([]float64, n)
		for i, out := range outputs {
			if name == "sides" {
				values[i] = out.DC
			} else {
				values[i] = math.Max(out.AC, 0)
			}
		}
		return values
	}
	lines := bufio.NewScanner(os.Stdin)
	for lines.Scan() {
		request, sheets, _ := strings.Cut(lines.Text(), " ")
		name, show := strings.CutPrefix(request, "values:")
		start := time.Now()
		values := calculate(name, sheets)
		sum := 0.0
		for _, value := range values {
			sum += value
		}
		took := time.Since(start).Seconds()
		if show {
			answer := bufio.NewWriter(os.Stdout)
			for _, value := range values {
				fmt.Fprint(answer, value, " ")
			}
			fmt.Fprintln(answer)
			answer.Flush()
			continue
		}
		fmt.Println(took, sum)
	}
}

// each makes a table with the results of work for 0 up to n, size numbers for each. More
// workers take equal parts, each in a goroutine.
func each(n, size, workers int, work func(i int, out []float64)) []float64 {
	values := make([]float64, n*size)
	part := func(from, to int) {
		for i := from; i < to; i++ {
			work(i, values[i*size:(i+1)*size])
		}
	}
	if workers == 1 {
		part(0, n)
		return values
	}
	var group sync.WaitGroup
	for w := range workers {
		group.Go(func() { part(n*w/workers, n*(w+1)/workers) })
	}
	group.Wait()
	return values
}

// bare is a cover that lets all light through.
type bare struct{}

func (bare) Transmits(float64) float64 { return 1 }

func systems(place solarpv.Place, module solarpv.ModuleModel, inverter solarpv.Inverter) map[string]solarpv.System {
	strings := solarpv.Strings{Module: module, Series: 18, Parallel: 1}
	array := func(mount solarpv.Mount) solarpv.Array {
		return solarpv.Array{Mount: mount, Source: strings, Cover: solarpv.PlainGlass(), Heating: solarpv.CloseRoofGlassGlass(), Spectrum: solarpv.MonoSpectrum()}
	}
	system := func(sky solarpv.SkyModel, inverter solarpv.Inverter, arrays ...solarpv.Array) solarpv.System {
		return solarpv.System{Place: place, Albedo: 0.2, Sky: sky, Arrays: arrays, Inverter: inverter}
	}
	return map[string]solarpv.System{
		"simple": system(solarpv.Perez, solarpv.PVWattsInverter(9000), solarpv.Array{Mount: solarpv.Panel{Tilt: 30, Azimuth: 200},
			Source: solarpv.Rated{Power: 10_000, Temperature: -0.0035}, Cover: solarpv.PlainGlass(), Heating: solarpv.CloseRoofGlassGlass()}),
		"sides": system(solarpv.EvenSky, solarpv.PVWattsInverter(9000), solarpv.Array{Mount: solarpv.Panel{Tilt: 30, Azimuth: 180}, Rows: solarpv.Rows{Cover: 0.5},
			Back: solarpv.Back{Share: 0.7}, Source: solarpv.Rated{Power: 10_000, Temperature: -0.0035}, Cover: bare{}, Heating: solarpv.OpenRackGlassGlass()}),
		"complex": system(solarpv.Perez, inverter, array(solarpv.Panel{Tilt: 35, Azimuth: 110}), array(solarpv.Panel{Tilt: 35, Azimuth: 250}),
			array(solarpv.Tracker{AxisAzimuth: 180, MaxAngle: 60})),
	}
}

func number(text string) int {
	value, err := strconv.Atoi(text)
	if err != nil {
		log.Fatal(err)
	}
	return value
}

func read[T any](name string, reader func(io.Reader) (T, error)) T {
	file, err := os.Open(name)
	if err != nil {
		log.Fatal(err)
	}
	defer file.Close()
	content, err := reader(bufio.NewReader(file))
	if err != nil {
		log.Fatal(err)
	}
	return content
}

// table has the numbers of each column.
type table map[string][]float64

func readTable(from io.Reader) (table, error) {
	lines, err := csv.NewReader(from).ReadAll()
	if err != nil {
		return nil, err
	}
	columns := table{}
	for k, name := range lines[0] {
		values := make([]float64, len(lines)-1)
		for i := range values {
			if values[i], err = strconv.ParseFloat(lines[i+1][k], 64); err != nil {
				return nil, err
			}
		}
		columns[name] = values
	}
	return columns, nil
}

func (t table) weather() ([]solarpv.Weather, []time.Time) {
	weather, times := make([]solarpv.Weather, len(t["unix"])), make([]time.Time, len(t["unix"]))
	for i := range weather {
		times[i] = time.Unix(int64(t["unix"][i]), 0).UTC()
		weather[i] = solarpv.Weather{Time: times[i], Light: solarpv.Sunlight{Global: t["ghi"][i], Direct: t["dni"][i], Diffuse: t["dhi"][i]},
			Air: t["temp_air"][i], Wind: t["wind_speed"][i], Water: t["precipitable_water"][i]}
	}
	return weather, times
}
