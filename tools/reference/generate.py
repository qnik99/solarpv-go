#!/usr/bin/env python3
"""Calculates the reference values of the Go tests with pvlib python.

    python3 -m venv .venv && .venv/bin/pip install -r tools/reference/requirements.txt
    .venv/bin/python tools/reference/generate.py

It writes testdata/*.csv. The inputs are always the same (fixed random seed).
"""
import pathlib

import numpy as np
import pandas as pd
import pvlib
from pvlib import atmosphere, iam, inverter, irradiance, pvsystem, solarposition, temperature
from pvlib.location import Location
from pvlib.modelchain import ModelChain

OUT = pathlib.Path(__file__).resolve().parents[2] / "testdata"
random = np.random.default_rng(20261228)


def write(name, **columns):
    table = pd.DataFrame({k: np.asarray(v, dtype=float) for k, v in columns.items()})
    table.to_csv(OUT / f"{name}.csv", index=False, float_format="%.17g", na_rep="NaN")
    print(f"{name}: {len(table)} rows")


def mixed(low, high, n, *special):
    """Random values, with the special ones first."""
    values = random.uniform(low, high, n)
    values[: len(special)] = special
    return random.permutation(values)


def sun():
    # Places: both poles, the equator, the date line, cities, and random ones.
    places = [(90, 0, 0), (-90, 0, 2800), (0, 0, 0), (51.5, 180, 0), (-16.8, -180, 5), (52.23, 21.01, 110),
              (40.42, -3.7, 650), (69.65, 18.96, 10), (1.35, 103.8, 15), (-33.87, 151.2, 20)]
    places += list(zip(random.uniform(-89, 89, 40), random.uniform(-180, 180, 40), random.uniform(0, 4500, 40)))
    rows = []
    for lat, lon, alt in places:
        start, end = pd.Timestamp("1950-01-01", tz="UTC").value // 10**9, pd.Timestamp("2100-01-01", tz="UTC").value // 10**9
        unix = random.integers(start, end, 40)
        pressure, temp = random.uniform(50000, 105000), random.uniform(-40, 45)
        times = pd.to_datetime(unix, unit="s", utc=True)
        p = solarposition.spa_python(times, lat, lon, alt, pressure, temp)
        distance = solarposition.nrel_earthsun_distance(times)
        extra = irradiance.get_extra_radiation(times)
        for i in range(len(unix)):
            rows.append((unix[i], lat, lon, alt, pressure, temp, *p.iloc[i][
                ["zenith", "apparent_zenith", "elevation", "apparent_elevation", "azimuth", "equation_of_time"]],
                distance.iloc[i], extra.iloc[i]))
    names = "unix latitude longitude altitude pressure temperature zenith apparent_zenith elevation " \
            "apparent_elevation azimuth equation_of_time distance extra"
    write("sun", **dict(zip(names.split(), zip(*rows))))


def panel():
    n = 2000
    c = dict(zenith=mixed(0, 100, n, 0, 85, 87, 89.99, 90, 90.01), sun_azimuth=mixed(0, 360, n, 0, 180, 360),
             tilt=mixed(0, 180, n, 0, 90, 180), azimuth=mixed(0, 360, n, 0, 180, 360),
             dhi=mixed(0.5, 500, n), dni=mixed(0, 1000, n, *([0] * 200)), extra=random.uniform(1320, 1415, n),
             albedo=random.uniform(0, 0.9, n))
    # Clear skies are rare in random values, so half of the rows get little diffuse light.
    c["dhi"] = np.where(random.random(n) < 0.5, c["dhi"] * 0.1, c["dhi"])
    c["ghi"] = c["dhi"] + c["dni"] * np.maximum(np.cos(np.radians(c["zenith"])), 0)
    airmass = atmosphere.get_relative_airmass(c["zenith"])
    c["airmass"] = airmass
    c["absolute_airmass"] = atmosphere.get_absolute_airmass(airmass, 90000.0)
    c["aoi"] = irradiance.aoi(c["tilt"], c["azimuth"], c["zenith"], c["sun_azimuth"])
    for model in ("isotropic", "haydavies", "reindl", "klucher", "perez"):
        total = irradiance.get_total_irradiance(
            c["tilt"], c["azimuth"], c["zenith"], c["sun_azimuth"], c["dni"], c["ghi"], c["dhi"], c["extra"],
            airmass, c["albedo"], model=model, diffuse_components=model != "klucher")
        c[model] = total["poa_sky_diffuse"]
        for part in ("isotropic", "circumsolar", "horizon"):
            c[f"{model}_{part}"] = total.get(f"poa_{part}", np.zeros(n))
    c["direct"], c["ground"] = total["poa_direct"], total["poa_ground_diffuse"]
    write("panel", **c)


def split():
    n = 1000
    ghi, zenith = mixed(0, 1300, n, 0, 0), mixed(0, 95, n, 0, 87, 87.01, 90)
    day = random.integers(1, 367, n)
    result = irradiance.erbs(ghi, zenith, day)
    write("split", ghi=ghi, zenith=zenith, extra=irradiance.get_extra_radiation(day),
          dni=result["dni"], dhi=result["dhi"], kt=result["kt"])


def cover():
    aoi = np.concatenate([np.linspace(0, 180, 361), [89.99, 90.01]])
    write("cover", aoi=aoi, plain=iam.physical(aoi), thick=iam.physical(aoi, 1.6, 10.0, 0.004),
          coated=iam.physical(aoi, n_ar=1.29), none=iam.physical(aoi, 1.0, 4.0, 0.002),
          ashrae=iam.ashrae(aoi), martin_ruiz=iam.martin_ruiz(aoi))


def heating():
    n = 300
    light, air, wind = mixed(0, 1300, n, 0), random.uniform(-40, 50, n), mixed(0, 25, n, 0)
    racks = temperature.TEMPERATURE_MODEL_PARAMETERS["sapm"]
    write("heating", light=light, air=air, wind=wind,
          **{name: temperature.sapm_cell(light, air, wind, p["a"], p["b"], p["deltaT"]) for name, p in racks.items()},
          faiman=temperature.faiman(light, air, wind), pvsyst=temperature.pvsyst_cell(light, air, wind, 20, 1.2, 0.2, 0.88),
          ross=temperature.ross(light, air, noct=45))


def power():
    n = 400
    light, cell = mixed(0, 1400, n, 0, 200, 1000), random.uniform(-30, 90, n)
    dc = mixed(0, 1.6 * 5000, n, 0, 5000, 1, 25, 30, 35)
    write("power", light=light, cell=cell, dc=pvsystem.pvwatts_dc(light, cell, 5000, -0.0035),
          low_light=pvsystem.pvwatts_dc(light, cell, 5000, -0.0035, k=0.02),
          into=dc, ac=inverter.pvwatts(dc, 5000), ac98=inverter.pvwatts(dc, 5000, 0.985))
    write("losses", usual=[pvsystem.pvwatts_losses()], other=[pvsystem.pvwatts_losses(1, 0, 4, 1, 1.5, 0.2, 2, -1, 5, 0)])


def chain():
    """Whole systems through pvlib's ModelChain, one day of each month."""
    rack = temperature.TEMPERATURE_MODEL_PARAMETERS["sapm"]
    cases = [((52.23, 21.01, 110), "perez", [(35, 180, 9000, "open_rack_glass_polymer")], 8000),
             ((40.42, -3.70, 650), "haydavies", [(10, 90, 6000, "close_mount_glass_glass"),
                                                 (10, 270, 4000, "close_mount_glass_glass")], 8500),
             ((-33.87, 151.2, 20), "perez", [(25, 0, 5000, "open_rack_glass_glass")], 6000),
             ((69.65, 18.96, 10), "reindl", [(90, 200, 3000, "insulated_back_glass_polymer")], 3000)]
    rows = []
    for number, (place, sky, arrays, limit) in enumerate(cases):
        location = Location(place[0], place[1], altitude=place[2])
        times = pd.DatetimeIndex([pd.Timestamp(2027, month, 15, hour, 30, tz="UTC") for month in range(1, 13) for hour in range(24)])
        sun = location.get_solarposition(times)
        clear = location.get_clearsky(times, model="haurwitz")["ghi"]
        ghi = (clear * random.uniform(0.1, 1.0, len(times))).clip(lower=0)
        parts = irradiance.erbs(ghi, sun["zenith"], times)
        weather = pd.DataFrame({"ghi": ghi, "dni": parts["dni"], "dhi": parts["dhi"],
                                "temp_air": random.uniform(-15, 38, len(times)), "wind_speed": random.uniform(0, 12, len(times))}, index=times)
        system = pvsystem.PVSystem(
            arrays=[pvsystem.Array(pvsystem.FixedMount(tilt, azimuth), albedo=0.2,
                                   module_parameters={"pdc0": watts, "gamma_pdc": -0.0035},
                                   temperature_model_parameters=rack[mount]) for tilt, azimuth, watts, mount in arrays],
            inverter_parameters={"pdc0": limit})
        run = ModelChain.with_pvwatts(system, location, transposition_model=sky).run_model(weather)
        many = len(arrays) > 1
        cells = run.results.cell_temperature if many else (run.results.cell_temperature,)
        dcs = run.results.dc if many else (run.results.dc,)
        for i, t in enumerate(times):
            w = weather.iloc[i]
            rows.append((number, t.value // 10**9, w.ghi, w.dni, w.dhi, w.temp_air, w.wind_speed,
                         cells[0].iloc[i], sum(d.iloc[i] for d in dcs), run.results.ac.iloc[i]))
    write("chain", **dict(zip("case unix ghi dni dhi air wind cell dc ac".split(), zip(*rows))))


if __name__ == "__main__":
    assert pvlib.__version__ == "0.16.2", pvlib.__version__
    OUT.mkdir(exist_ok=True)
    for make in (sun, panel, split, cover, heating, power, chain):
        make()
