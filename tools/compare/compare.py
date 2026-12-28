"""Compares the speed of this package with pvlib, on the same weather and the same systems.

    python tools/compare/compare.py

Reading files, building the system and starting processes are not timed, for either side. The runs take turns, so that
other work on the machine meets both. The energy must agree, or the comparison stops.
"""

import os

for name in ("OMP_NUM_THREADS", "OPENBLAS_NUM_THREADS", "MKL_NUM_THREADS"):
    os.environ[name] = "1"  # one core has to mean one core

import multiprocessing
import pathlib
import statistics
import subprocess
import sys
import tempfile
import time

import numpy as np
import pandas as pd

import pvlib
from pvlib import inverter, irradiance, pvsystem, temperature
from pvlib.location import Location
from pvlib.modelchain import ModelChain

ROOT = pathlib.Path(__file__).parents[2]
MODULES = ROOT / "testdata" / "modules.csv"
LOCATION = Location(52.23, 21.01, altitude=110)
CORES = os.cpu_count()


def make_weather(step):
    times = pd.date_range("2027-01-01", "2028-01-01", freq=step, inclusive="left", tz="UTC") + pd.Timedelta(step) / 2
    random = np.random.default_rng(1)
    zenith = LOCATION.get_solarposition(times)["zenith"]
    ghi = LOCATION.get_clearsky(times, model="haurwitz")["ghi"] * random.uniform(0.1, 1.0, len(times))
    parts = irradiance.erbs(ghi, zenith, times)
    return pd.DataFrame({"ghi": ghi, "dni": parts["dni"], "dhi": parts["dhi"], "temp_air": random.uniform(-15, 38, len(times)),
                         "wind_speed": random.uniform(0, 12, len(times))}, index=times)


def inverter_on_power(chain):
    """ModelChain itself would apply the PVWatts inverter to the voltages and currents of a diode model too."""
    dc = chain.results.dc
    chain.results.ac = inverter.pvwatts(dc if isinstance(dc, pd.Series) else dc["p_mp"], 9000)


def model(kind):
    if kind == "rated":
        module, options = {"pdc0": 10000, "gamma_pdc": -0.0035}, {"dc_model": "pvwatts"}
        shape = {}
    else:
        module, options = pvsystem.retrieve_sam(path=str(MODULES)).iloc[:, 0], {"dc_model": "cec"}
        shape = {"modules_per_string": 18, "strings": 2}
    array = pvsystem.Array(pvsystem.FixedMount(30, 200), albedo=0.2, module_parameters=module, **shape,
                           temperature_model_parameters=temperature.TEMPERATURE_MODEL_PARAMETERS["sapm"]["close_mount_glass_glass"])
    return ModelChain(pvsystem.PVSystem(arrays=[array], inverter_parameters={"pdc0": 9000}), LOCATION, ac_model=inverter_on_power,
                      aoi_model="physical", spectral_model="no_loss", temperature_model="sapm", losses_model="no_loss",
                      transposition_model="perez", **options)


def prepare(weather, workers):
    """Runs once in every process, before the timing."""
    global parts, models
    parts = [weather.iloc[i] for i in np.array_split(np.arange(len(weather)), workers)]
    models = {kind: model(kind) for kind in ("rated", "strings")}


def part(job):
    kind, number = job
    return models[kind].run_model(parts[number]).results.ac.to_numpy()


def main():
    print(f"pvlib {pvlib.__version__}, numpy {np.__version__}, Python {sys.version.split()[0]}, "
          f"{subprocess.run(['go', 'version'], capture_output=True, text=True, check=True).stdout.split()[2]}, {CORES} threads")
    print(f"load of the machine before: {os.getloadavg()[0]:.1f}")
    print("| Weather | Modules | Cores | pvlib | This package | Times faster |\n|---|---|---|---|---|---|")
    with tempfile.TemporaryDirectory() as folder:
        program = pathlib.Path(folder) / "compare"
        subprocess.run(["go", "build", "-o", program, "./tools/compare"], cwd=ROOT, check=True)
        for step, repeats in (("1h", 9), ("5min", 5)):
            weather = make_weather(step)
            file = pathlib.Path(folder) / f"{step}.csv"
            table = weather.copy()
            table.insert(0, "unix", weather.index.as_unit("s").asi8)
            table.to_csv(file, index=False, float_format="%.17g")
            for workers in (1, CORES):
                prepare(weather, 1)
                environment = os.environ | ({"GOMAXPROCS": "1"} if workers == 1 else {})
                with multiprocessing.get_context("spawn").Pool(workers, prepare, (weather, workers)) as pool, \
                        subprocess.Popen([program, file, MODULES, str(workers)], env=environment, text=True,
                                         stdin=subprocess.PIPE, stdout=subprocess.PIPE) as go:
                    assert go.stdout.readline() == "ready\n"
                    hours = pd.Timedelta(step).total_seconds() / 3600
                    for kind in ("rated", "strings"):
                        ours, theirs = [], []
                        for repeat in range(repeats + 1):  # the first one only warms up
                            print(kind, file=go.stdin, flush=True)
                            seconds, energy = map(float, go.stdout.readline().split())
                            start = time.perf_counter()
                            jobs = [(kind, i) for i in range(workers)]
                            ac = np.concatenate(list(map(part, jobs)) if workers == 1 else pool.map(part, jobs, chunksize=1))
                            took = time.perf_counter() - start
                            assert np.isclose(energy, np.nansum(ac) * hours, rtol=1e-9), (energy, np.nansum(ac) * hours)
                            if repeat:
                                ours.append(seconds)
                                theirs.append(took)
                        a, b = statistics.median(theirs), statistics.median(ours)
                        print(f"| {len(weather):,} × {step} | {kind} | {'1' if workers == 1 else f'all {workers} threads'} "
                              f"| {a * 1000:,.0f} ms ({min(theirs) * 1000:,.0f}–{max(theirs) * 1000:,.0f}) "
                              f"| {b * 1000:,.1f} ms ({min(ours) * 1000:,.1f}–{max(ours) * 1000:,.1f}) | {a / b:.1f} |", flush=True)
                    go.stdin.close()
    print(f"load of the machine after: {os.getloadavg()[0]:.1f}")


if __name__ == "__main__":
    main()
