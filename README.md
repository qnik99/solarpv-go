# solarpv-go

Solar PV calculations in Go: the position of the sun, the sunlight on a tilted
panel, the cell temperature, the DC power, the losses and the inverter.

The models are converted from [pvlib python](https://github.com/pvlib/pvlib-python)
0.16.2 and checked against it. This is an independent project. The pvlib project
does not endorse it.

It uses only the standard library of Go and needs Go 1.26 or newer.

## Example

```go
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
outputs, err := system.Run(weather) // one Output for each Weather
```

[example_test.go](example_test.go) has the whole program. A `System` is one
inverter with any number of arrays. Add the results of several systems for a plant
with several inverters.

**The time matters.** The sun is calculated for the exact moment. Hourly weather is
usually the mean of an hour, so use the middle of that hour as its time.

## Models

| Step | Models | In pvlib |
|---|---|---|
| Position of the sun | Solar position algorithm of NREL | `solarposition.spa_python` |
| Light above the atmosphere | Spencer | `irradiance.get_extra_radiation` |
| Direct and diffuse from global light | Erbs | `irradiance.erbs` |
| Air mass | Kasten and Young | `atmosphere.get_relative_airmass` |
| Light of the sky on the panel | Even sky, Hay-Davies, Reindl, Klucher, Perez | `irradiance.get_sky_diffuse` |
| Reflection at the cover | Physical (with or without coating), ASHRAE, Martin and Ruiz | `iam` |
| Cell temperature | Sandia, Faiman, PVsyst, Ross | `temperature` |
| DC power, losses, inverter | PVWatts version 5, low light by Marion | `pvsystem`, `inverter` |

**Not included:** shading by objects or other rows, trackers, panels with two active
sides, snow, dirt or ageing over time, the current and voltage of modules (single
diode), strings and their voltage limits, spectral effects, clear-sky models and
weather downloads.

## Many goroutines

- Every function is safe to call from many goroutines at the same time. The package
  keeps no state between calls.
- Many goroutines can run one `System`, as long as none of them changes it.
- `RunParallel` spreads one calculation over several goroutines, gives exactly the
  same results as `Run`, and stops when its context ends.
- A `Cover` or `Heating` of your own must be safe to share too.

A year of hourly weather took 89 ms with one worker and 11 ms with 16 on a laptop
with 8 cores that was also doing other work. `go test -bench .` measures it.

## How it is checked

- **Against pvlib:** [testdata](testdata) holds values that pvlib calculated for
  random and special inputs: 2,000 positions of the sun from 1950 to 2100 and from
  pole to pole, and 2,000 panels for each sky model. The largest difference of any
  quantity is below 0.000000001 in its own unit.
- **Whole systems:** four systems on four latitudes agree with pvlib's `ModelChain`
  for one day of each month.
- **Against the report:** the sun position gives the worked example in the report of
  its algorithm (NREL/TP-560-34302).

These checks show that the conversion is right. They do not show how well the models
fit a real plant. No measurements were compared.

## Where it differs from pvlib

- `Run` refuses missing or impossible weather with an error. pvlib's `ModelChain`
  gives 0 W for a missing value.
- Without any diffuse light, Perez gives 0. pvlib gives "not a number".
- Klucher treats a sky without global light as overcast.
- The King sky model is left out. pvlib 0.17 removes it.

## Development

```bash
go test -race ./...
```

To calculate the pvlib values again:

```bash
python3 -m venv .venv && .venv/bin/pip install -r tools/reference/requirements.txt
.venv/bin/python tools/reference/generate.py
```

## Licence

BSD-3-Clause, the licence of pvlib python. The code is converted from pvlib, so
[LICENSE](LICENSE) keeps its three copyright notices of 2013, 2014 and 2023.
