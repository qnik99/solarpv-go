# solarpv-go

Solar PV calculations in Go: the position of the sun, the sunlight on a tilted
panel, the cell temperature, the voltage and current of modules and strings, the
losses and the inverter.

The models are converted from [pvlib python](https://github.com/pvlib/pvlib-python)
0.16.2 and checked against it. This is an independent project. The pvlib project
does not endorse it.

It uses only the standard library of Go and needs Go 1.26 or newer.

```bash
go get github.com/qnik99/solarpv-go
```

Before version 1.0, names and functions can still change.

## Example

```go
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
outputs, err := system.Run(weather) // one Output for each Weather
```

[example_test.go](example_test.go) has the whole program. A `System` is one
inverter with any number of arrays. Add the results of several systems for a plant
with several inverters.

**Three kinds of modules.** `Rated` needs only the rated power. `SandiaStrings` takes
the measured modules of the Sandia laboratories. `Strings` knows the
voltage and current of each string, so it can check them against the inverter:

```go
module, err := solarpv.FitDatasheet(solarpv.Datasheet{
	MaxPower:      solarpv.Point{Voltage: 44.8, Current: 13.62},
	OpenCircuit:   53.4,
	ShortCircuit:  14.31,
	CurrentChange: 0.00046, // 0.046% for each °C
	VoltageChange: -0.0025, // -0.25% for each °C
})
input := solarpv.Input{MaxVoltage: 1000, TrackLow: 200, TrackHigh: 850, MaxCurrent: 30}
fewest, most, err := input.SeriesRange(module, -20, 70) // modules in one string
source := solarpv.Strings{Module: module, Series: 16, Parallel: 2, Input: input}
```

About one data sheet in five has no exact answer: no single diode module gives all
its rounded values. `FitDatasheet` then returns an error and never a poor fit.
`ReadCECModules` reads the public list of the California Energy Commission, which
has fitted values for more than 20,000 modules, and `ReadCECInverters` the one of
inverters.

**Files of PVsyst.** `ReadPAN` and `ReadOND` read the files that makers give for their
modules and inverters:

```go
module, err := solarpv.ReadPAN(panFile) // any io.Reader
inverter, err := solarpv.ReadOND(ondFile)
system.Inverter = inverter.Inverter // its curves, and less power in hot air
system.Arrays[0].Cover = module.Cover
system.Arrays[0].Source = solarpv.Strings{Module: module.Module, Series: 22, Parallel: 12,
	Input: inverter.Input(10)} // these strings use 10 trackers
```

A file can disagree with its own data sheet. A real module in the tests of pvlib loses 0.30%
of its power for each °C by its values and 0.34% by its data sheet, which is 1.7% less power
at 60 °C.
`module.Module.WithPowerChange(module.PowerChange)` follows the data sheet.

**Trackers, shade and double-sided panels.** Any array can have rows that shade each
other, a horizon, and panels with two active sides:

```go
array := solarpv.Array{
	Mount:   solarpv.Tracker{AxisAzimuth: 180, MaxAngle: 55, Backtrack: true}, // or a fixed Panel
	Rows:    solarpv.Rows{Cover: 0.4, BlocksUp: 2, BlocksBeside: 3},
	Horizon: solarpv.Horizon{{Azimuth: 90, Elevation: 5}, {Azimuth: 180, Elevation: 2}, {Azimuth: 270, Elevation: 12}},
	Back:    solarpv.Back{Share: 0.75, Loss: 0.05}, // for double-sided panels
	// and Source, Cover and Heating as above
}
```

`SunTracker` follows the sun with two axes, alone or in a field in which the trackers
shade each other.

**A chimney or a tree.** `Near` shades single cells of a fixed array. `Strings` then find
the best point of the whole circuit with its bypass diodes:

```go
array.Near = solarpv.Near{
	Layout: solarpv.Layout{Across: 8, Up: 3, Width: 1.05, Height: 1.7, Groups: 3},
	Obstacles: []solarpv.Obstacle{ // in m from the middle of the array
		solarpv.Box{East: 1, North: -1, Bottom: -1, Top: 1.8, Width: 0.8, Depth: 0.8},
		solarpv.Post{East: -6, North: -5, Bottom: -4, Top: 7, Radius: 2, Through: 0.3}, // a tree
	},
}
```

A little shade costs much: on one made-up roof, a chimney that took 5% of the light took
22% of the DC energy.

`Rows.Cover` is the width of the panels of a row divided by the distance from row to
row. The two numbers of blocks say how many groups of cells with a bypass diode the
shade meets. `Back.Share` is the bifaciality of the data sheet. For sloping ground, `Ground.Along` gives the angles.

**The time matters.** The sun is calculated for the exact moment. Hourly weather is
usually the mean of an hour, so use the middle of that hour as its time.

**Weather files.** `ReadEPW`, `ReadTMY3` and `ReadPVGIS` read typical years. They set the
time to the moment that belongs to the light:

```go
file, err := solarpv.ReadEPW(from) // any io.Reader
system.Place = file.Place
outputs, err := system.Run(file.InYear(2027).Weather)
```

**The energy over the years.** `Yield` runs a usual year with panels that get older, and
says how sure the result is. P50 is the expected energy. P90 is what the plant reaches in
9 of 10 cases, the number that banks ask for:

```go
yield, err := system.Yield(ctx, weather, solarpv.Life{ // weather of one whole year
	Years:       25,
	Ageing:      0.6, // percent of the new power in each year
	Uncertainty: solarpv.UsualUncertainty(),
}, 0)
p50, p90 := yield.InYear(1, 50), yield.InYear(1, 90) // kWh in the first year
total := yield.Total(25, 90)                         // kWh in all 25 years together
```

`UsualUncertainty` is the example of a report of the International Energy Agency
(IEA-PVPS T13-12:2018, table 15) and not your plant: put your own numbers there. Good and bad years balance
over time, but a wrong model or a wrong guess of the ageing does not. `Spread` finds the
difference from year to year from the energy of real years.

## Models

| Step | Models | In pvlib |
|---|---|---|
| Files of modules and inverters | PAN and OND of PVsyst | `iotools.read_panond` |
| Weather files | EPW, TMY3, typical years of PVGIS (CSV and EPW) | `iotools` |
| Position of the sun | Solar position algorithm of NREL | `solarposition.spa_python` |
| Light above the atmosphere | Spencer | `irradiance.get_extra_radiation` |
| Sunrise, noon and sunset | The same algorithm, solved for the horizon | `solarposition.sun_rise_set_transit_spa` |
| Light without clouds | Ineichen and Perez, simplified Solis, Bird, Haurwitz | `clearsky` |
| Haze and turbidity | Kasten, Bird and Hulstrom, Ångström | `atmosphere` |
| Direct and diffuse from global light | Erbs, Erbs-Driesse, Orgill-Hollands, Boland, Louche, DISC, and DIRINT for series | `irradiance` |
| Light at the ground from a sensor on a panel | Driesse | `irradiance.ghi_from_poa_driesse_2024` |
| Air mass | Kasten and Young | `atmosphere.get_relative_airmass` |
| Light of the sky on the panel | Even sky, Hay-Davies, Reindl, Klucher, Perez, Perez-Driesse | `irradiance.get_sky_diffuse` |
| Trackers with one axis | With and without turning back, on flat or sloping ground | `tracking.singleaxis` |
| Trackers with two axes | Exact shade in a field of equal trackers | none |
| Shade of near things | Cell groups with bypass diodes, solved as one circuit | none |
| Resistance of the cables | As a part of the circuit | `pvsystem.dc_ohmic_losses` |
| Shade of the next row on direct light | Anderson and Jensen, with blocks by Martínez-Moreno | `shading.shaded_fraction1d`, `shading.direct_martinez` |
| Light of the sky and the ground between rows | Exact geometry for endless even rows | `bifacial.infinite_sheds` |
| Light on the back of double-sided panels | The same geometry, with any of the sky models | `bifacial.infinite_sheds` |
| Reflection at the cover | Physical (with or without coating), ASHRAE, Martin and Ruiz, Sandia, Schlick, measured | `iam` |
| Reflection of diffuse light | Marion, for any cover | `iam.marion_diffuse` |
| Colours of the light | Sandia, First Solar | `spectrum.spectral_factor_*` |
| Cell temperature | Sandia, Faiman, Faiman with heat to a cold sky, PVsyst, Ross, SAM for roofs | `temperature` |
| Cells that store heat | Prilliman for short steps, Fuentes | `temperature.prilliman`, `temperature.fuentes` |
| Wind at another height | Power law | `atmosphere.windspeed_powerlaw` |
| Snow on the panels | NREL (Marion) with sliding, Townsend for months | `snow` |
| Dirt on the panels | HSU (Coello and Boyle), Kimber | `soiling` |
| Voltage and current of a module | Single diode: De Soto, CEC, PVsyst | `pvsystem.calcparams_*`, `pvsystem.singlediode` |
| Module by measurements | Sandia (SAPM) | `pvsystem.sapm` |
| Module from a data sheet | De Soto | `ivtools.sdm.fit_desoto` |
| DC power, losses, inverter | PVWatts version 5, low light by Marion | `pvsystem`, `inverter` |
| DC power by efficiency | Huld (as in PVGIS), ADR | `pvarray` |
| Transformer | Losses with and without load | `transformer.simple_efficiency` |
| Light from the ground | The same all year, or by moment, for example with snow; lakes | `albedo.inland_water_dvoracek` |
| Energy over the years | Steady ageing before the inverter, P50, P90 and any other chance | none |
| Inverter with a curve for each voltage | Sandia, with one or more trackers | `inverter.sandia`, `inverter.sandia_multi` |
| Inverter by measured points | As in PVsyst: up to its limit for the temperature of the air | none |

**Not included.** pvlib has these, and this package does not:

- the extra losses of thin film: `ReadPAN` refuses amorphous modules
- modules from laboratory measurements (IEC 61853) and from measured curves
- finding clear moments in measured light
- the smoother power of a large plant when clouds pass
- light on each part of a double-sided panel, and ground that is not equally bright (ANTS-2D)
- the world map of turbidity, weather downloads and the formats of single networks
- the full spectrum of the light (SPECTRL2) and four more factors for the colours
- simpler formulas for steps that have a better model here

Neither of the two has the lighter shade of the first and last row.

## Many goroutines

- Every function is safe to call from many goroutines at the same time. The package
  keeps no state between calls.
- Many goroutines can run one `System`, as long as none of them changes it.
- `RunParallel` spreads one calculation over several goroutines, gives exactly the
  same results as `Run`, and stops when its context ends.
- Snow, dirt and stored heat depend on the moments before. Those functions take a whole
  series, and their results go into `Weather` for `Run`.
- A `Mount`, `Source`, `Cover`, `Heating`, `Spectrum` or `Inverter` of your own must be safe to share too.

## Speed

This package against pvlib, each in its own best way: any formula or shortcut may be used
inside, as long as the inputs and the results are the same. The numbers are the middle of
3 tests, with the lowest and the highest behind. 105,120 moments are a year in steps of
5 minutes, and 8,760 a year in hours.

| Calculation, times in ms | Amount | pvlib | pvlib, 16 processes | This package without goroutines | This package with 16 goroutines | One core: times as fast |
|---|---|---|---|---|---|---|
| Position of the sun | 105,120 moments | 587 (579–600) | 69.5 (65.1–75.3) | 431 (430–434) | 59.3 (58.3–59.4) | 1.36 |
| Light on a tilted panel (Perez) | 105,120 moments | 30.0 (30.0–30.1) | 14.0 (13.9–17.5) | 30.2 (30.0–35.8) | 4.4 (4.2–5.3) | 0.99 |
| Tracker that turns back, and its angle to the sun | 105,120 moments | 34.1 (33.9–34.1) | 7.6 (7.3–10.5) | 37.9 (37.8–38.2) | 4.7 (4.7–4.8) | 0.90 |
| Best point of a module (single diode) | 105,120 moments | 149 (148–163) | 18.2 (17.1–18.5) | 140 (140–140) | 11.4 (11.0–11.6) | 1.07 |
| Module from its data sheet | 420 data sheets | 1,261 (1,259–1,265) | 168 (166–169) | 2.1 (2.0–2.2) | 0.9 (0.8–0.9) | 609.04 |
| Whole system, simple: one roof | 105,120 moments | 652 (646–653) | 92.7 (91.6–109) | 533 (530–543) | 61.8 (60.8–66.2) | 1.22 |
| Whole system, double-sided rows | 8,760 moments | 69.6 (69.6–69.9) | 36.9 (35.4–45.2) | 50.9 (50.5–52.1) | 6.9 (6.8–7.2) | 1.37 |
| Whole system, complex: two roofs and a tracker, strings, spectrum, an inverter with three inputs | 105,120 moments | 2,109 (2,108–2,145) | 424 (420–483) | 959 (958–981) | 97.4 (97.3–103) | 2.20 |

- **With goroutines**, this package is 7 to 22 times as fast as pvlib in one process for a
  year of data, and 1.2 to 5 times as fast as pvlib with 16 processes. Those have to be
  started and given the weather first, which is not counted.
- **Position of the sun:** its own fast cosine and fewer sines make the difference. It is
  most of the work in the simple system and in the double-sided rows.
- **Module from a data sheet:** pvlib gives five unknowns to a general solver, about 345
  tries for each module. Here only two unknowns are left, about 14 tries, and the other
  three follow directly. These are sheets that pvlib can fit without help.
- **Complex system:** the usual `ModelChain` of pvlib calculates seven points of each diode
  curve, and the system needs one. With a step of your own that leaves out the others,
  pvlib takes 1,350 ms, or 216 ms with 16 processes.
- **The other formulas** take about the same time on one core, because pvlib works on a
  whole year in one call with fast array operations.

Before the timing, every single value has to agree. They do to 8 digits or more, and to 4
digits for the double-sided rows, where pvlib shortens some sums. One clock times both
sides, and the CPU time shows that one core is one core. Measured on a laptop with a Xeon
W-11955M, 8 cores and 16 threads, that did little else (2 to 3% busy): no CI job ran, and
a run that met one was repeated. pvlib 0.16.2 ran on Python 3.14 without the optional
numba package, which can speed up its position of the sun. Reading files is not counted.
[tools/compare](tools/compare) does it all again.

## How it is checked

- **Against pvlib:** [testdata](testdata) holds values that pvlib calculated for
  random and special inputs: 2,000 positions of the sun from 1950 to 2100 and from
  pole to pole, and 2,000 panels for each sky model. The largest difference of these
  quantities is below 0.000000001 in its own unit.
- **Modules:** 340 curves of 300 real modules and one PVsyst module, from -40 to 90 °C,
  agree with pvlib's exact method. The largest difference anywhere is 0.000005 V, in
  the voltage of a string at its maximum power, where the curve is flat. For the same
  300 data sheets, both find the same 239 modules. This package finds one more.
- **Models of Sandia:** 100 inverters and 80 modules agree with pvlib, and so does a whole
  system of two roofs at one inverter.
- **Light and sunrise:** 600 clear skies, 800 split moments, a series of 60 days and 300
  sensors agree with pvlib. Sunrise and sunset agree to 2 seconds up to 60 degrees of
  latitude. Closer to the poles, the sun is checked to be at the horizon.
- **Shade on a part of an array:** 200 circuits with up to 60 modules agree with the sum of
  pvlib's diode curves to 0.0002% of the power. The shade of near things and of trackers
  agrees with light that is followed in small steps.
- **Snow, dirt and heat:** series of 30 to 100 days and 500 random moments agree with pvlib,
  as do the two efficiency models and the transformer.
- **Energy over the years:** a million simulated lives of a plant give the same energy as the
  formulas within 0.3%, for chances from 50 to 99%. That is with differences that add up, the
  usual way. When they multiply, P90 moves by up to 0.4% and P99 by up to 3%. A published
  P90 comes out right, and each year is the same as a whole run with panels of that age.
- **Weather files:** four files of four formats give the values that pvlib reads.
- **Files of PVsyst:** one PAN and one OND file with invented products. All values are the ones
  that pvlib reads. 300 points of the module agree with pvlib, and 500 moments of the
  inverter with the same rules in scipy. The two real files in the tests of pvlib pass the
  same checks, and their curves give the efficiencies that PVsyst wrote into them. They are
  not part of this repository. No results of PVsyst itself were compared.
- **Data sheets:** a fitted module gives its data sheet back. That was also checked once
  for all 17,426 modules that could be fitted in the list of 21,535.
- **Whole systems:** four systems on four latitudes, and one with strings, agree with
  pvlib's `ModelChain` for one day of each month.
- **Trackers and rows:** 1,500 positions of a tracker and 1,500 of rows agree with pvlib,
  and so do whole systems with a tracker and with shaded rows.
- **Double-sided panels:** a fixed field, a field of upright fences and one with trackers
  agree with pvlib's model of endless rows to 0.000000001 W/m², when its sums run over
  all rows. pvlib itself stops after some rows, which makes up to 0.2 W/m² difference.
- **Without pvlib:** all light that comes in between two rows lands on a front, a back or
  the ground. The shade, the view of the sky and the light on the ground agree with
  rays from many points, on flat and sloping ground. A tracker that turns back leaves no
  shade.
- **Against the report:** the sun position gives the worked example in the report of
  its algorithm (NREL/TP-560-34302).

These checks show that the conversion is right. They do not show how well the models
fit a real plant. No measurements were compared.

## Where it differs from pvlib

- `Run` refuses missing or impossible weather with an error. pvlib's `ModelChain`
  gives 0 W for a missing value.
- Without any diffuse light, Perez gives 0. pvlib gives "not a number".
- Klucher treats a sky without global light as overcast.
- `FitDatasheet` tries several starting points and checks its answer. pvlib's
  `fit_desoto` starts from one, which failed for 258 of the 300 modules.
- `ModelChain` applies the PVWatts inverter to the voltages and currents of a diode
  model too. Here it gets only the power.
- pvlib leaves it to you to put shade and output together. Here `Run` does it. The
  bright sky around the sun disappears together with the sun.
- Rows hide more of the sky here than by pvlib's `shading.sky_diffuse_passias`: 7.7% and
  not 1.3% for panels at 30 degrees that cover 60% of the ground. Traced rays and
  pvlib's own model for double-sided panels also give 7.7%.
- At night a tracker stands flat, and a `SandiaInverter` takes its night power from the
  grid. pvlib gives "not a number".
- In the EPW files of PVGIS, the light is from one moment of each hour, and the hours of the
  sample file are in universal time although its header names another zone. pvlib gives
  the start of the hour in the zone of the header, 1 hour and 11 minutes too early for the
  light there. `ReadEPW` takes the moment from the file and the zone that fits the sun.
- Where sunrise or sunset is on another date in universal time, pvlib takes the sun of a
  wrong day. At 49 degrees north in eastern Asia that is about 2 minutes.
- `SplitSeries` also gives a result for a single moment. pvlib's `dirint` needs an option
  for that.
- `SnowSlide`, `SettlingDirt` and `SteadyDirt` give shares that go into `Weather` as `Snow`
  and `Dirt`. pvlib's `ModelChain` has no place for them. All arrays of a system get the
  same.
- pvlib has no trackers with two axes and no near things. `SunTracker` and `Near` are
  additions. The sky light that near things and other trackers hide is not counted, and
  the inverter is taken to find the best of several maxima, which not every one does.
- pvlib has no function for a horizon. `Horizon` is an addition that only its own tests
  check.
- pvlib's `read_panond` gives the values of a PAN or OND file as they are. `ReadPAN` and
  `ReadOND` make a module and an inverter of them. A PAN file has no light and saturation
  current: they come from its short circuit and open circuit, and the power has to agree
  with the data sheet within 2%.
- The help of PVsyst does not say what an inverter does outside of its three voltages, or in
  air above its last temperature. Here the outer curve and the last limit stay.
- pvlib has no tracking range or current limit of the inverter for strings. `Input` is
  an addition, and only its own tests check it.
- The King sky model is left out. pvlib 0.17 removes it.

## Development

```bash
go test -race ./...
```

To calculate the pvlib values or the speed again:

```bash
python3 -m venv .venv && .venv/bin/pip install -r tools/reference/requirements.txt
.venv/bin/python tools/reference/generate.py # the values
.venv/bin/python tools/compare/compare.py    # the speed, about three minutes
```

Set `PVLIB_TESTS` to the folder `tests` in the source of pvlib to make the samples of weather
files again. This also copies its two real PAN and OND files to `testdata/local`, which Git
ignores, and `go test` then checks them too.

## Licence

BSD-3-Clause, the licence of pvlib python. The code is converted from pvlib, so
[LICENSE](LICENSE) keeps its three copyright notices of 2013, 2014 and 2023.

## Credits

The models are the work of the authors and contributors of pvlib python, and of the
researchers named in the comments of the code. When you publish results, please cite pvlib
python, as its authors ask: Anderson, K., Hansen, C., Holmgren, W., Jensen, A., Mikofski, M.,
and Driesse, A., "pvlib python: 2023 project update", Journal of Open Source Software, 8(92),
5994, 2023, [doi.org/10.21105/joss.05994](https://doi.org/10.21105/joss.05994).

[testdata](testdata) has small samples of these sources. All of them were taken from the
copies in pvlib python and its tests:

| Files | Source |
|---|---|
| `modules.csv`, `inverters.csv` | California Energy Commission, [lists of solar equipment](https://solarequipment.energy.ca.gov/), as prepared for the [System Advisor Model](https://github.com/NatLabRockies/SAM) (SAM) of NREL |
| `sandia_modules.csv` | Sandia National Laboratories, measured modules, from the libraries of SAM |
| `typical.pvgis`, `typical.epw` | Data and calculations based on [PVGIS](https://joint-research-centre.ec.europa.eu/photovoltaic-geographical-information-system-pvgis_en) – © European Union, Joint Research Centre |
| `typical.tmy3`, `cold.tmy3` | NREL, National Solar Radiation Data Base, typical years TMY3: Wilcox and Marion, [NREL/TP-581-43156](https://www.osti.gov/biblio/928611), 2008 |
| `turbidity.csv`, `turbidity_months.csv` | World map of turbidity of [SoDa](https://www.soda-pro.com/help/general-knowledge/linke-turbidity-factor), by Remund and others |

The weather files and the lists are shortened. The products in `module.pan` and
`inverter.ond` are invented. The other tables are values that pvlib calculated, some of them
from these samples.

PVsyst is software of PVsyst SA. This project only reads its files. It is not connected with
PVsyst SA, the pvlib project, or any other maker, laboratory or authority named here, and
none of them endorses it.

## Support and guarantee

This is a free project. Please report mistakes as issues on GitHub, but there is no promise
of an answer or a repair. It comes without any guarantee, as the [LICENSE](LICENSE) says. A
result can be wrong, so check it in another way before money or safety depends on it.
