// Command compare times this package for compare.py, which does the same with pvlib.
//
// It reads the weather, does one calculation for each line that it receives, and
// answers with the seconds and the energy in Wh.
package main

import (
	"bufio"
	"context"
	"encoding/csv"
	"fmt"
	"log"
	"os"
	"strconv"
	"time"

	"github.com/qnik99/solarpv-go"
)

func main() {
	log.SetFlags(0)
	if len(os.Args) != 4 {
		log.Fatal("use: compare weather.csv modules.csv workers")
	}
	weather, step, err := readWeather(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	file, err := os.Open(os.Args[2])
	if err != nil {
		log.Fatal(err)
	}
	modules, err := solarpv.ReadCECModules(file)
	if err != nil {
		log.Fatal(err)
	}
	workers, err := strconv.Atoi(os.Args[3])
	if err != nil {
		log.Fatal(err)
	}
	systems := map[string]solarpv.System{
		"rated":   system(solarpv.Rated{Power: 10_000, Temperature: -0.0035}),
		"strings": system(solarpv.Strings{Module: modules[0].Module, Series: 18, Parallel: 2}),
	}
	fmt.Println("ready")
	for lines := bufio.NewScanner(os.Stdin); lines.Scan(); {
		start := time.Now()
		var outputs []solarpv.Output
		if workers == 1 {
			outputs, err = systems[lines.Text()].Run(weather)
		} else {
			outputs, err = systems[lines.Text()].RunParallel(context.Background(), weather, workers)
		}
		took := time.Since(start)
		if err != nil {
			log.Fatal(err)
		}
		energy := 0.0
		for _, out := range outputs {
			energy += out.AC * step.Hours()
		}
		fmt.Println(took.Seconds(), energy)
	}
}

func system(source solarpv.Source) solarpv.System {
	return solarpv.System{
		Place: solarpv.Place{Latitude: 52.23, Longitude: 21.01, Altitude: 110}, Albedo: 0.2, Sky: solarpv.Perez,
		Arrays:   []solarpv.Array{{Mount: solarpv.Panel{Tilt: 30, Azimuth: 200}, Source: source, Cover: solarpv.PlainGlass(), Heating: solarpv.CloseRoofGlassGlass()}},
		Inverter: solarpv.PVWattsInverter(9000),
	}
}

func readWeather(name string) ([]solarpv.Weather, time.Duration, error) {
	file, err := os.Open(name)
	if err != nil {
		return nil, 0, err
	}
	defer file.Close()
	lines, err := csv.NewReader(bufio.NewReader(file)).ReadAll()
	if err != nil {
		return nil, 0, err
	}
	weather := make([]solarpv.Weather, len(lines)-1)
	for i, line := range lines[1:] {
		var v [6]float64
		for k := range v {
			if v[k], err = strconv.ParseFloat(line[k], 64); err != nil {
				return nil, 0, err
			}
		}
		weather[i] = solarpv.Weather{Time: time.Unix(int64(v[0]), 0).UTC(),
			Light: solarpv.Sunlight{Global: v[1], Direct: v[2], Diffuse: v[3]}, Air: v[4], Wind: v[5]}
	}
	return weather, weather[1].Time.Sub(weather[0].Time), nil
}
