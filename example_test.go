package solarpv_test

import (
	"fmt"
	"log"
	"os"
	"time"

	"github.com/qnik99/solarpv-go"
)

func ExampleSystem_Run() {
	system := solarpv.System{
		Place:  solarpv.Place{Latitude: 52.23, Longitude: 21.01, Altitude: 110},
		Albedo: 0.2,
		Sky:    solarpv.Perez,
		Arrays: []solarpv.Array{{
			Mount:   solarpv.Panel{Tilt: 35, Azimuth: 180},
			Source:  solarpv.Rated{Power: 10_000, Temperature: -0.0035},
			Cover:   solarpv.PlainGlass(),
			Heating: solarpv.OpenRackGlassPolymer(),
		}},
		Losses:   solarpv.PVWattsLosses(),
		Inverter: solarpv.InverterForAC(8_000),
	}
	outputs, err := system.Run([]solarpv.Weather{{
		Time:  time.Date(2027, 6, 21, 10, 30, 0, 0, time.UTC), // the middle of 10:00 to 11:00
		Light: solarpv.Sunlight{Global: 850, Direct: 800, Diffuse: 130},
		Air:   24,
		Wind:  3,
	}})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%.0f W/m² on the panel, cells at %.0f °C, %.0f W\n",
		outputs[0].Arrays[0].Irradiance.Total(), outputs[0].Arrays[0].CellTemperature, outputs[0].AC)
	// Output: 953 W/m² on the panel, cells at 49 °C, 7222 W
}

func ExampleYield() {
	// System.Yield gives this for a real system and the weather of a usual year.
	plant := solarpv.Yield{Uncertainty: solarpv.UsualUncertainty()}
	for year := range 25 {
		plant.Energy = append(plant.Energy, 10_000*(1-0.006*(float64(year)+0.5))) // kWh
	}
	fmt.Printf("first year: %.0f kWh expected, %.0f kWh in 9 of 10 cases\n", plant.InYear(1, 50), plant.InYear(1, 90))
	fmt.Printf("last year: %.0f kWh expected, %.0f kWh in 9 of 10 cases\n", plant.InYear(25, 50), plant.InYear(25, 90))
	fmt.Printf("25 years: %.0f MWh expected, %.0f MWh in 9 of 10 cases\n", plant.Total(25, 50)/1000, plant.Total(25, 90)/1000)
	// Output:
	// first year: 9970 kWh expected, 9092 kWh in 9 of 10 cases
	// last year: 8530 kWh expected, 6556 kWh in 9 of 10 cases
	// 25 years: 231 MWh expected, 204 MWh in 9 of 10 cases
}

func ExampleInput_SeriesRange() {
	module, err := solarpv.FitDatasheet(solarpv.Datasheet{
		MaxPower:      solarpv.Point{Voltage: 44.8, Current: 13.62},
		OpenCircuit:   53.4,
		ShortCircuit:  14.31,
		CurrentChange: 0.00046, // 0.046% for each °C
		VoltageChange: -0.0025, // -0.25% for each °C
	})
	if err != nil {
		log.Fatal(err)
	}
	input := solarpv.Input{MaxVoltage: 1000, TrackLow: 200, TrackHigh: 850, MaxCurrent: 30}
	fewest, most, err := input.SeriesRange(module, -20, 70)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%d to %d modules in a string\n", fewest, most)

	roof := solarpv.Strings{Module: module, Series: 16, Parallel: 2, Input: input}
	point := roof.Operate(900, 50)
	fmt.Printf("%.0f V and %.1f A, %.0f W\n", point.Voltage, point.Current, point.Power())
	// Output:
	// 6 to 16 modules in a string
	// 661 V and 24.6 A, 16279 W
}

func ExampleReadPAN() {
	panFile, err := os.Open("testdata/module.pan")
	if err != nil {
		log.Fatal(err)
	}
	defer panFile.Close()
	ondFile, err := os.Open("testdata/inverter.ond")
	if err != nil {
		log.Fatal(err)
	}
	defer ondFile.Close()

	module, err := solarpv.ReadPAN(panFile)
	if err != nil {
		log.Fatal(err)
	}
	inverter, err := solarpv.ReadOND(ondFile)
	if err != nil {
		log.Fatal(err)
	}
	input := inverter.Input(inverter.Trackers) // all of them
	fewest, most, err := input.SeriesRange(module.Module, -20, 70)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%s: %d to %d in a string\n", module.Name, fewest, most)

	source := solarpv.Strings{Module: module.Module, Series: 26, Parallel: 20, Input: input}
	point := source.Operate(900, 50)
	dc := []solarpv.DC{{Power: point.Power(), Voltage: point.Voltage}}
	fmt.Printf("%.1f kW of DC, %.1f kW of AC in air of 30 °C\n", point.Power()/1000, inverter.Inverter.ACAt(dc, 30)/1000)
	fmt.Printf("at most %.1f kW of AC in air of 55 °C\n", inverter.Inverter.ACAt(dc, 55)/1000)
	// Output:
	// ET SOLAR ET-M772BH550GL: 15 to 27 in a string
	// 238.7 kW of DC, 235.0 kW of AC in air of 30 °C
	// at most 157.5 kW of AC in air of 55 °C
}
