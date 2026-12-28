package solarpv_test

import (
	"fmt"
	"log"
	"time"

	"github.com/qnik99/solarpv-go"
)

func ExampleSystem_Run() {
	system := solarpv.System{
		Place:  solarpv.Place{Latitude: 52.23, Longitude: 21.01, Altitude: 110},
		Albedo: 0.2,
		Sky:    solarpv.Perez,
		Arrays: []solarpv.Array{{
			Panel:   solarpv.Panel{Tilt: 35, Azimuth: 180},
			Module:  solarpv.Module{Power: 10_000, Temperature: -0.0035},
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
