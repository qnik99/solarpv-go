"""Compares the speed of this package with pvlib, on the same inputs.

    python tools/compare/compare.py [calculation ...]

Each calculation runs in four ways: pvlib in one process, pvlib in one process for each thread of the machine, Go without
goroutines on one core, and Go with one goroutine for each thread. Reading files, building systems and starting processes
are not timed. The four ways take turns, so that other work on the machine meets all of them. The sums of the results must
agree, or the comparison stops.

pvlib gets whole arrays, which is its fast way. Where it has several methods with the same result, the fastest counts.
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
import warnings

import numpy as np
import pandas as pd

import pvlib
from pvlib import atmosphere, inverter, irradiance, pvsystem, solarposition, temperature, tracking
from pvlib.bifacial import infinite_sheds
from pvlib.ivtools import sdm
from pvlib.location import Location
from pvlib.modelchain import ModelChain

ROOT = pathlib.Path(__file__).parents[2]
MODULES, INVERTERS = ROOT / "testdata" / "modules.csv", ROOT / "testdata" / "inverters.csv"
PLACE = Location(52.23, 21.01, altitude=110)
THREADS = os.cpu_count()
HEAT = temperature.TEMPERATURE_MODEL_PARAMETERS["sapm"]
MONO = (0.85914, -0.020880, -0.0058853, 0.12029, 0.026814, -0.0017810)

# name: (what, step of the weather or number of data sheets, how closely the sums agree, runs)
CALCULATIONS = {
    "sun": ("Position of the sun", "5min", 1e-9, 7),
    "light": ("Light on a tilted panel (Perez)", "5min", 1e-9, 7),
    "tracker": ("Tracker that turns back", "5min", 1e-9, 7),
    "diode": ("Best point of a module (single diode)", "5min", 1e-9, 5),
    "fit": ("Module from its data sheet", 400, 1e-4, 5),
    "simple": ("Whole system, simple: one roof", "5min", 1e-9, 5),
    "sides": ("Whole system, double-sided rows", "1h", 1e-3, 5),
    "complex": ("Whole system, complex: two roofs and a tracker, strings, spectrum, an inverter with three inputs", "5min", 1e-9, 3),
}


def make_table(step):
    times = pd.date_range("2027-01-01", "2028-01-01", freq=step, inclusive="left", tz="UTC") + pd.Timedelta(step) / 2
    n, random = len(times), np.random.default_rng(1)
    sun = PLACE.get_solarposition(times)
    ghi = PLACE.get_clearsky(times, model="haurwitz")["ghi"] * random.uniform(0.1, 1.0, n)
    parts = irradiance.erbs(ghi, sun["zenith"], times)
    return pd.DataFrame({"ghi": ghi, "dni": parts["dni"], "dhi": parts["dhi"], "temp_air": random.uniform(-15, 38, n), "wind_speed": random.uniform(0, 12, n),
                         "precipitable_water": random.uniform(0.3, 4, n), "zenith": sun["apparent_zenith"], "azimuth": sun["azimuth"],
                         "extra": irradiance.get_extra_radiation(times), "light": random.uniform(1, 1100, n), "cell": random.uniform(-10, 70, n)}, index=times)


def pick_inverter(modules, inverters):
    """The one that suits three strings of 18 modules best."""
    voltage, power = 18 * modules.iloc[:, 0]["V_mp_ref"], 54 * modules.iloc[:, 0]["V_mp_ref"] * modules.iloc[:, 0]["I_mp_ref"]
    miss = np.abs(np.log(inverters.loc["Vdco"].astype(float) / voltage)) + np.abs(np.log(inverters.loc["Pdco"].astype(float) / power))
    return int(np.argmin(miss.to_numpy()))


def simple_inverter(chain):
    chain.results.ac = inverter.pvwatts(chain.results.dc, 9000)


def simple_system():
    array = pvsystem.Array(pvsystem.FixedMount(30, 200), albedo=0.2, module_parameters={"pdc0": 10000, "gamma_pdc": -0.0035},
                           temperature_model_parameters=HEAT["close_mount_glass_glass"])
    return ModelChain(pvsystem.PVSystem(arrays=[array], inverter_parameters={"pdc0": 9000}), PLACE, dc_model="pvwatts", ac_model=simple_inverter,
                      aoi_model="physical", spectral_model="no_loss", temperature_model="sapm", losses_model="no_loss", transposition_model="perez")


def complex_system(modules, inverters):
    module = modules.iloc[:, 0].copy()
    module["first_solar_spectral_coefficients"] = MONO
    arrays = [pvsystem.Array(mount, albedo=0.2, module_parameters=module, modules_per_string=18, strings=1,
                             temperature_model_parameters=HEAT["close_mount_glass_glass"])
              for mount in (pvsystem.FixedMount(35, 110), pvsystem.FixedMount(35, 250),
                            pvsystem.SingleAxisTrackerMount(axis_tilt=0, axis_azimuth=180, max_angle=60, backtrack=False))]
    return ModelChain(pvsystem.PVSystem(arrays=arrays, inverter_parameters=inverters.iloc[:, pick_inverter(modules, inverters)]), PLACE, dc_model="cec",
                      ac_model="sandia", aoi_model="physical", spectral_model="first_solar", temperature_model="sapm", losses_model="no_loss",
                      transposition_model="perez")


def fit(m):
    return sdm.fit_desoto(*(float(m[k]) for k in ("V_mp_ref", "I_mp_ref", "V_oc_ref", "I_sc_ref", "alpha_sc", "beta_oc")), int(m["N_s"]))[0]


def prepare(table, workers, sheets):
    """Runs once in every process, before the timing."""
    global parts, chosen, modules, diode, chains
    warnings.simplefilter("ignore")
    parts = [table.iloc[i] for i in np.array_split(np.arange(len(table)), workers)]
    chosen = np.array_split(np.array(sheets, dtype=int), workers)
    modules = pvsystem.retrieve_sam(path=str(MODULES))
    m = modules.iloc[:, 0]
    diode = [m[k] for k in ("alpha_sc", "a_ref", "I_L_ref", "I_o_ref", "R_sh_ref", "R_s", "Adjust")]
    chains = {"simple": simple_system(), "complex": complex_system(modules, pvsystem.retrieve_sam(path=str(INVERTERS)))}


def part(job):
    name, number = job
    t = parts[number]
    if name == "sun":
        return solarposition.spa_python(t.index, 52.23, 21.01, altitude=110, pressure=atmosphere.alt2pres(110), temperature=t["temp_air"],
                                        delta_t=67.0)["apparent_elevation"].sum()
    if name == "light":
        return irradiance.get_total_irradiance(30, 200, t["zenith"], t["azimuth"], t["dni"], t["ghi"], t["dhi"], t["extra"], model="perez",
                                               albedo=0.2)["poa_global"].sum()
    if name == "tracker":
        return np.nansum(tracking.singleaxis(t["zenith"], t["azimuth"], axis_azimuth=180, max_angle=60, backtrack=True, gcr=0.4)["surface_tilt"])
    if name == "diode":
        circuit = pvsystem.calcparams_cec(t["light"].to_numpy(), t["cell"].to_numpy(), *diode)
        return np.sum(pvsystem.max_power_point(*circuit, method="newton")["p_mp"])
    if name == "fit":
        return sum(fit(modules.iloc[:, i])["I_L_ref"] for i in chosen[number])
    if name == "sides":
        sun = solarposition.spa_python(t.index, 52.23, 21.01, altitude=110, pressure=atmosphere.alt2pres(110), temperature=t["temp_air"], delta_t=67.0)
        light = infinite_sheds.get_irradiance(30, 180, sun["apparent_zenith"], sun["azimuth"], 0.5, 1.0, 2.0, t["ghi"], t["dhi"], t["dni"], 0.2, bifaciality=0.7,
                                              shade_factor=0)["poa_global"]
        cell = temperature.sapm_cell(light, t["temp_air"], t["wind_speed"], **HEAT["open_rack_glass_glass"])
        return np.nansum(pvsystem.pvwatts_dc(light, cell, 10000, -0.0035))
    weather = t[["ghi", "dni", "dhi", "temp_air", "wind_speed", "precipitable_water"]]
    return np.nansum(np.maximum(chains[name].run_model(weather).results.ac, 0))


def good_sheets(count):
    """Data sheets that pvlib can fit from its own starting values, with the right answer. It cannot do many of them."""
    good, sheets = [], pvsystem.retrieve_sam(path=str(MODULES))
    for number in range(len(sheets.columns)):
        m = sheets.iloc[:, number]
        try:
            f = fit(m)
        except RuntimeError:
            continue
        here = pvsystem.singlediode(*pvsystem.calcparams_desoto(1000, 25, **{k: f[k] for k in ("alpha_sc", "a_ref", "I_L_ref", "I_o_ref", "R_sh_ref", "R_s")}))
        if min(f["R_s"], f["R_sh_ref"]) > 0 and np.allclose([here["i_sc"], here["v_oc"], here["v_mp"]], [m["I_sc_ref"], m["V_oc_ref"], m["V_mp_ref"]], rtol=1e-5):
            good.append(number)
    return [good[i % len(good)] for i in range(count)]


def milliseconds(times):
    value = statistics.median(times) * 1000
    return f"{value:,.0f} ms" if value >= 20 else f"{value:.1f} ms"


def main():
    warnings.simplefilter("ignore")
    names = sys.argv[1:] or list(CALCULATIONS)
    print(f"pvlib {pvlib.__version__}, numpy {np.__version__}, Python {sys.version.split()[0]}, "
          f"{subprocess.run(['go', 'version'], capture_output=True, text=True, check=True).stdout.split()[2]}, {THREADS} threads", file=sys.stderr)
    if not sys.argv[1:]:
        print(f"| Calculation | Amount | Python | Python, {THREADS} processes | Go without goroutines | Go with {THREADS} goroutines |\n|---|---|---|---|---|---|")
    chosen = pick_inverter(pvsystem.retrieve_sam(path=str(MODULES)), pvsystem.retrieve_sam(path=str(INVERTERS)))
    with tempfile.TemporaryDirectory() as folder:
        program = pathlib.Path(folder) / "compare"
        subprocess.run(["go", "build", "-o", program, "./tools/compare"], cwd=ROOT, check=True)
        for name in names:
            what, amount, tolerance, repeats = CALCULATIONS[name]
            sheets = good_sheets(amount) if name == "fit" else []
            table = make_table("1h" if name == "fit" else amount)
            file = pathlib.Path(folder) / f"{name}.csv"
            table.assign(unix=table.index.as_unit("s").asi8).to_csv(file, index=False, float_format="%.17g")
            prepare(table, 1, sheets)
            own = parts, globals()["chosen"]

            def start(workers):
                environment = os.environ | ({"GOMAXPROCS": "1"} if workers == 1 else {})
                process = subprocess.Popen([program, file, MODULES, INVERTERS, str(chosen), str(workers)], env=environment, text=True,
                                           stdin=subprocess.PIPE, stdout=subprocess.PIPE)
                assert process.stdout.readline() == "ready\n"
                return process

            with start(1) as one, start(THREADS) as many, multiprocessing.get_context("spawn").Pool(THREADS, prepare, (table, THREADS, sheets)) as pool:
                def go(process):
                    print(name, *sheets, file=process.stdin, flush=True)
                    return tuple(map(float, process.stdout.readline().split()))

                def python(run, workers):
                    begin = time.perf_counter()
                    total = sum(run([(name, i) for i in range(workers)]))
                    return time.perf_counter() - begin, total

                pool.map(abs, range(THREADS), chunksize=1)  # all processes are there
                ways = (lambda: python(lambda jobs: list(map(part, jobs)), 1), lambda: python(lambda jobs: pool.map(part, jobs, chunksize=1), THREADS),
                        lambda: go(one), lambda: go(many))
                took = [[] for _ in ways]
                for repeat in range(repeats + 1):  # the first one only warms up
                    for way, times in zip(ways, took):
                        seconds, total = way()
                        if way is ways[0]:
                            right = total
                        assert np.isclose(total, right, rtol=tolerance), (name, total, right)
                        if repeat:
                            times.append(seconds)
                assert own[0] is parts
                size = f"{amount} data sheets" if name == "fit" else f"{len(table):,} moments"
                print(f"| {what} | {size} | {' | '.join(map(milliseconds, took))} |", flush=True)
                print("  spread in ms:", " ".join(f"{min(t) * 1000:.1f}–{max(t) * 1000:.1f}" for t in took), file=sys.stderr, flush=True)
                one.stdin.close()
                many.stdin.close()


if __name__ == "__main__":
    main()
