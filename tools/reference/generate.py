#!/usr/bin/env python3
"""Calculates the reference values of the Go tests with pvlib python.

    python3 -m venv .venv && .venv/bin/pip install -r tools/reference/requirements.txt
    .venv/bin/python tools/reference/generate.py

It writes testdata/*.csv. The inputs are always the same (fixed random seed). The names of some of the later tables
make only those, for example: generate.py tracker rows
"""
import json
import os
import pathlib
import shutil
import sys
from unittest import mock

import numpy as np
import pandas as pd
import pvlib
from pvlib import (albedo, atmosphere, clearsky, iam, inverter, iotools, irradiance, pvarray, pvsystem, shading, snow, soiling, solarposition, spectrum,
                   temperature, tracking, transformer)
from pvlib.bifacial import infinite_sheds, utils
from pvlib.ivtools import sdm
from pvlib.location import Location
from pvlib.modelchain import ModelChain
from scipy import interpolate, stats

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


MODULES = pathlib.Path(pvlib.__file__).parent / "data" / "sam-library-cec-modules-2019-03-05.csv"


def listed(n):
    """The head of the CEC list and the same random modules every time, also as a file for the Go tests."""
    lines = MODULES.read_text().splitlines()
    chosen = sorted(np.random.default_rng(7).choice(np.arange(3, len(lines)), n, replace=False))
    (OUT / "modules.csv").write_text("\n".join(lines[:3] + [lines[i] for i in chosen]) + "\n")
    return pvsystem.retrieve_sam(path=str(OUT / "modules.csv"))


def curve():
    """Points of the curve, solved by pvlib's slow and exact method."""
    modules = listed(300)
    rows = []
    pan = dict(alpha_sc=0.0045, gamma_ref=1.05, mu_gamma=-0.0004, I_L_ref=13.9, I_o_ref=2.5e-11, R_sh_ref=350.0,
               R_sh_0=1400.0, R_s=0.2, cells_in_series=66)
    for number in range(len(modules.columns) + 40):
        light, cell = random.choice([1000.0, random.uniform(1, 1300)]), random.uniform(-40, 90)
        if number < len(modules.columns):
            m = modules.iloc[:, number]
            circuit = pvsystem.calcparams_cec(light, cell, *(float(m[k]) for k in (
                "alpha_sc", "a_ref", "I_L_ref", "I_o_ref", "R_sh_ref", "R_s", "Adjust")))
        else:
            number = -1
            circuit = pvsystem.calcparams_pvsyst(light, cell, **pan)
        p = pvsystem.singlediode(*circuit, method="brentq")
        lambertw = pvsystem.singlediode(*circuit)["p_mp"]
        voltage, current = random.uniform(0, 1.05) * p["v_oc"], random.uniform(0, 1) * p["i_sc"]
        rows.append((number, light, cell, *circuit, p["i_sc"], p["v_oc"], p["v_mp"], p["i_mp"], p["p_mp"], lambertw,
                     voltage, pvsystem.i_from_v(voltage, *circuit),  # brentq stops at the open circuit
                     current, pvsystem.v_from_i(current, *circuit, method="brentq")))
    write("curve", **dict(zip("module light cell IL I0 Rs Rsh nNsVth isc voc vmp imp pmp lambertw "
                              "voltage current_there current voltage_there".split(), zip(*rows))))


def fit():
    """Fits of data sheets, NaN where there is none with real resistances.

    fit_desoto often fails from its own starting values, and sometimes reports success far from the data sheet. So it
    starts from several values here, and an answer counts only if it gives the data sheet back.
    """
    modules = pvsystem.retrieve_sam(path=str(OUT / "modules.csv"))
    names = ("I_L_ref", "I_o_ref", "R_s", "R_sh_ref", "a_ref")
    rows = []
    for number in range(len(modules.columns)):
        m = modules.iloc[:, number]
        vmp, imp, voc, isc, alpha, beta = (float(m[k]) for k in ("V_mp_ref", "I_mp_ref", "V_oc_ref", "I_sc_ref", "alpha_sc", "beta_oc"))
        found = [np.nan] * 5
        for ideality in (1.0, 0.8, 1.2, 1.5, 0.6, 2.0):
            for part in (0.6, 0.3, 0.9, 0.05):
                for shunt in (100.0, 1000.0):
                    if not np.isnan(found[0]):
                        continue
                    a = ideality * 8.617333e-5 * 298.15 * voc / 0.65  # N_s is sometimes wrong
                    guess = {"a_0": a, "Rs_0": part * (voc - vmp) / imp, "Rsh_0": shunt, "Io_0": isc * np.exp(-voc / a)}
                    try:
                        f, _ = sdm.fit_desoto(vmp, imp, voc, isc, alpha, beta, int(m["N_s"]), init_guess=guess)
                    except RuntimeError:
                        continue
                    if min(f[k] for k in names) < 0:
                        continue
                    circuit = {k: f[k] for k in (*names, "alpha_sc")}
                    here = pvsystem.singlediode(*pvsystem.calcparams_desoto(1000, 25, **circuit))
                    warm = pvsystem.singlediode(*pvsystem.calcparams_desoto(1000, 27, **circuit))
                    if np.allclose([here[k] for k in ("i_sc", "v_oc", "v_mp", "p_mp")] + [warm["v_oc"]],
                                   [isc, voc, vmp, vmp * imp, voc + 2 * beta], rtol=1e-5):
                        found = [f[k] for k in names]
        rows.append((number, *found))
    write("fit", **dict(zip("module IL I0 Rs Rsh a".split(), zip(*rows))))


def strings():
    """Two strings of 18 modules on a roof through ModelChain, one day of each month."""
    m = pvsystem.retrieve_sam(path=str(OUT / "modules.csv")).iloc[:, 0]
    location = Location(52.23, 21.01, altitude=110)
    times = pd.DatetimeIndex([pd.Timestamp(2027, month, 15, hour, 30, tz="UTC") for month in range(1, 13) for hour in range(24)])
    zenith = location.get_solarposition(times)["zenith"]
    ghi = (location.get_clearsky(times, model="haurwitz")["ghi"] * random.uniform(0.1, 1.0, len(times))).clip(lower=0)
    parts = irradiance.erbs(ghi, zenith, times)
    weather = pd.DataFrame({"ghi": ghi, "dni": parts["dni"], "dhi": parts["dhi"], "temp_air": random.uniform(-15, 38, len(times)),
                            "wind_speed": random.uniform(0, 12, len(times))}, index=times)
    array = pvsystem.Array(pvsystem.FixedMount(30, 200), albedo=0.2, module_parameters=m, modules_per_string=18, strings=2,
                           temperature_model_parameters=temperature.TEMPERATURE_MODEL_PARAMETERS["sapm"]["close_mount_glass_glass"])
    run = ModelChain(pvsystem.PVSystem(arrays=[array], inverter_parameters={"pdc0": 9000}), location, dc_model="cec", ac_model="pvwatts",
                     aoi_model="physical", spectral_model="no_loss", temperature_model="sapm", losses_model="no_loss",
                     transposition_model="perez").run_model(weather).results
    write("strings", unix=times.as_unit("s").asi8, **weather, **{k: run.dc[k] for k in ("v_mp", "i_mp", "p_mp")},
          ac=inverter.pvwatts(run.dc["p_mp"].to_numpy(), 9000))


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


def tracker():
    n = 1500
    c = dict(zenith=mixed(0, 100, n, 0, 89.99, 90, 90.01), sun_azimuth=mixed(0, 360, n, 0, 90, 180, 270, 360),
             axis_tilt=mixed(-30, 30, n, *([0] * 400)), axis_azimuth=mixed(0, 360, n, *([180] * 300), *([0] * 100)),
             max=mixed(30, 90, n, *([90] * 300)), back=random.integers(0, 2, n), cover=random.uniform(0.1, 0.9, n),
             slope=mixed(-20, 20, n, *([0] * 400)))
    rows = []
    for i in range(n):
        v = {k: c[k][i] for k in c}
        one = tracking.singleaxis(v["zenith"], v["sun_azimuth"], v["axis_tilt"], v["axis_azimuth"], v["max"], bool(v["back"]),
                                  v["cover"], v["slope"])
        rows.append([one[k].item() for k in ("tracker_theta", "surface_tilt", "surface_azimuth", "aoi")])
    write("tracker", **c, **dict(zip(("rotation", "tilt", "azimuth", "aoi"), np.array(rows).T)))


def rows():
    """Shade between rows. The rotation is any angle, not only one that a tracker would choose."""
    n = 1500
    c = dict(zenith=mixed(0, 90, n, 0, 89.99), sun_azimuth=mixed(0, 360, n, 0, 180, 360), axis_tilt=mixed(-30, 30, n, *([0] * 400)),
             axis_azimuth=random.uniform(0, 360, n), rotation=mixed(-90, 90, n, 0, 90, -90), cover=random.uniform(0.05, 1, n),
             slope=mixed(-20, 20, n, *([0] * 400)), up=random.integers(1, 7, n), beside=random.integers(1, 5, n))
    c["shaded"] = shading.shaded_fraction1d(c["zenith"], c["sun_azimuth"], c["axis_azimuth"], c["rotation"], collector_width=c["cover"],
                                            pitch=1.0, axis_tilt=c["axis_tilt"], cross_axis_slope=c["slope"])
    tilt = np.abs(c["rotation"])
    phi = shading.projected_solar_zenith_angle(c["zenith"], c["sun_azimuth"], c["axis_tilt"], c["axis_azimuth"])
    # For flat ground. The height has no effect with enough rows.
    each = [(t, r, p, g) for t, r, p, g in zip(tilt, c["rotation"], phi, c["cover"])]
    c["row_sky"] = [utils.vf_row_sky_2d_integ(t, g) for t, _, _, g in each]
    c["row_ground"] = [utils.vf_row_ground_2d_integ(t, g) for t, _, _, g in each]
    c["ground_sky"] = [utils.vf_ground_sky_2d_integ(t, g, 0.5, 1.0, max_rows=2000) for t, _, _, g in each]
    c["ground_sun"] = [utils._unshaded_ground_fraction(r, p, g, max_rows=50) for _, r, p, g in each]
    # With direct light alone, the loss is the share of it that is lost.
    c["loss"] = shading.direct_martinez(1000, 1000, c["shaded"], np.ceil(c["shaded"] * c["up"]) * c["beside"], c["up"] * c["beside"])
    write("rows", **c)


def ground():
    n = 300
    c = dict(tilt=mixed(0, 40, n, 0), azimuth=mixed(0, 360, n, 0, 180), axis=mixed(0, 360, n, 0, 180))
    c["axis_tilt"] = tracking.calc_axis_tilt(c["azimuth"], c["tilt"], c["axis"])
    c["slope"] = [tracking.calc_cross_axis_tilt(*v) for v in zip(c["azimuth"], c["tilt"], c["axis"], c["axis_tilt"])]
    write("ground", **c)


def field():
    """A tracker through ModelChain, and rows of fixed panels put together from pvlib's parts."""
    location = Location(38.7, -4.1, altitude=600)
    times = pd.DatetimeIndex([pd.Timestamp(2027, month, 15, tz="UTC") + pd.Timedelta(minutes=30 * half + 15)
                              for month in range(1, 13) for half in range(48)])
    air = random.uniform(-5, 40, len(times))
    sun = location.get_solarposition(times, temperature=air)  # as ModelChain does it
    ghi = (location.get_clearsky(times, model="haurwitz")["ghi"] * random.uniform(0.1, 1.0, len(times))).clip(lower=0)
    parts = irradiance.erbs(ghi, sun["zenith"], times)
    weather = pd.DataFrame({"ghi": ghi, "dni": parts["dni"], "dhi": parts["dhi"], "temp_air": air,
                            "wind_speed": random.uniform(0, 12, len(times))}, index=times)
    rack = temperature.TEMPERATURE_MODEL_PARAMETERS["sapm"]["open_rack_glass_glass"]
    module = {"pdc0": 100000, "gamma_pdc": -0.0035}
    mount = pvsystem.SingleAxisTrackerMount(axis_azimuth=180, max_angle=55, backtrack=True, gcr=0.4)
    chain = ModelChain.with_pvwatts(
        pvsystem.PVSystem(arrays=[pvsystem.Array(mount, albedo=0.25, module_parameters=module, temperature_model_parameters=rack)],
                          inverter_parameters={"pdc0": 90000}), location, transposition_model="perez").run_model(weather).results

    tilt, azimuth, cover, up, beside = 30, 180, 0.6, 2, 3
    extra = irradiance.get_extra_radiation(times)
    aoi = irradiance.aoi(tilt, azimuth, sun["apparent_zenith"], sun["azimuth"])
    sky = irradiance.perez(tilt, azimuth, weather["dhi"], weather["dni"], extra, sun["apparent_zenith"], sun["azimuth"],
                           atmosphere.get_relative_airmass(sun["apparent_zenith"]), return_components=True)
    shaded = shading.shaded_fraction1d(sun["apparent_zenith"], sun["azimuth"], azimuth - 90, tilt, collector_width=cover, pitch=1.0)
    shaded = shaded.where(shaded > 1e-9, 0)
    direct = irradiance.beam_component(tilt, azimuth, sun["apparent_zenith"], sun["azimuth"], weather["dni"]) * (1 - shaded)
    phi = shading.projected_solar_zenith_angle(sun["apparent_zenith"], sun["azimuth"], 0, azimuth - 90)
    left = utils.vf_row_sky_2d_integ(tilt, cover) / ((1 + np.cos(np.radians(tilt))) / 2)
    lit = utils._unshaded_ground_fraction(tilt, phi.to_numpy(), cover, max_rows=50, max_zenith=90)
    bright = 0.25 * (lit * (ghi - weather["dhi"]) + utils.vf_ground_sky_2d_integ(tilt, cover, 0.5, 1.0, max_rows=2000) * weather["dhi"])
    # The closed form, because vf_row_ground_2d_integ is not exact.
    view = (1 + 1 / cover - np.sqrt(1 / cover**2 + 2 / cover * np.cos(np.radians(tilt)) + 1)) / 2
    diffuse = (sky["poa_circumsolar"] * (1 - shaded) + (sky["poa_isotropic"] + sky["poa_horizon"]) * left).clip(lower=0).fillna(0) \
        + bright * view
    blocks = 1 - np.ceil(shaded * up) * beside / (1 + up * beside)
    inside = direct * blocks * iam.physical(aoi) + diffuse
    cell = temperature.sapm_cell(direct + diffuse, weather["temp_air"], weather["wind_speed"], **rack)
    dc = pvsystem.pvwatts_dc(inside, cell, 100000, -0.0035) * (1 - pvsystem.pvwatts_losses() / 100)
    write("field", unix=times.as_unit("s").asi8, **weather, tracker_tilt=mount.get_orientation(sun["apparent_zenith"], sun["azimuth"])["surface_tilt"].fillna(0),
          tracker_dc=chain.dc.fillna(0), tracker_ac=chain.ac, shaded=shaded, rows_dc=dc, rows_ac=inverter.pvwatts(dc.to_numpy(), 90000))


def back():
    """Double-sided panels by pvlib's model of endless rows, with an even sky.

    pvlib stops some sums after a few rows. The columns with "exact" have the same model with the full sums.
    """
    location = Location(47.4, 8.5, altitude=430)
    times = pd.DatetimeIndex([pd.Timestamp(2027, month, 15, tz="UTC") + pd.Timedelta(minutes=30 * half + 15)
                              for month in range(1, 13) for half in range(48)])
    air, wind = random.uniform(-10, 35, len(times)), random.uniform(0, 12, len(times))
    sun = location.get_solarposition(times, temperature=air)
    zenith, azimuth = sun["apparent_zenith"].to_numpy(), sun["azimuth"].to_numpy()
    ghi = (location.get_clearsky(times, model="haurwitz")["ghi"] * random.uniform(0.1, 1.0, len(times))).clip(lower=0)
    parts = irradiance.erbs(ghi, sun["zenith"], times)
    ghi, dni, dhi = ghi.to_numpy(), parts["dni"].to_numpy(), parts["dhi"].to_numpy()
    extra = irradiance.get_extra_radiation(times).to_numpy()
    turning = tracking.singleaxis(zenith, azimuth, axis_azimuth=180, max_angle=60, backtrack=True, gcr=0.4)
    whole = {"vf_row_ground_2d_integ": lambda tilt, gcr, **_: utils.vf_row_sky_2d_integ(180 - tilt, gcr),
             "vf_ground_sky_2d_integ": lambda tilt, gcr, height, pitch, max_rows, original=utils.vf_ground_sky_2d_integ, **_:
             original(tilt, gcr, 0.5, 1.0, max_rows=800),
             "_unshaded_ground_fraction": lambda tilt, phi, gcr, original=utils._unshaded_ground_fraction:
             original(tilt, phi, gcr, max_rows=50, max_zenith=90)}
    rows = []
    for number, (tilt, facing, cover) in enumerate((
            (np.full(len(times), 30.0), np.full(len(times), 180.0), 0.5), (np.full(len(times), 90.0), np.full(len(times), 90.0), 0.2),
            (np.nan_to_num(turning["surface_tilt"]), np.nan_to_num(turning["surface_azimuth"], nan=90.0), 0.4))):
        def light(model="isotropic"):
            through = [iam.physical(irradiance.aoi(t, a, zenith, azimuth)) for t, a in ((tilt, facing), (180 - tilt, facing + 180))]
            return infinite_sheds.get_irradiance(tilt, facing, zenith, azimuth, cover, 1.0, 1 / cover, ghi, dhi, dni, 0.3, model=model,
                                                 dni_extra=extra, iam_front=through[0], iam_back=through[1], bifaciality=0.7, shade_factor=-0.05)
        usual = light()
        with mock.patch.multiple(utils, **whole):
            exact = light()
        around = light("haydavies")
        for i, t in enumerate(times):
            rows.append((number, t.value // 10**9, ghi[i], dni[i], dhi[i], air[i], wind[i], usual["poa_front"][i], usual["poa_back"][i],
                         exact["poa_front"][i], exact["poa_back"][i], exact["poa_global"][i], around["poa_back_sky_diffuse"][i]))
    write("back", **dict(zip("case unix ghi dni dhi air wind front back exact_front exact_back exact_total even_back_sky".split(),
                             zip(*rows))))


def sample(name, file, n):
    """The head of a list of SAM and the same random lines every time, also as a file for the Go tests."""
    lines = (MODULES.parent / file).read_text(encoding="utf-8", errors="ignore").splitlines()
    chosen = sorted(random.choice(np.arange(3, len(lines)), n, replace=False))
    (OUT / f"{name}.csv").write_text("\n".join(lines[:3] + [lines[i] for i in chosen]) + "\n")
    return pvsystem.retrieve_sam(path=str(OUT / f"{name}.csv"))


def sandia():
    """Inverters and modules by the models of Sandia."""
    inverters = sample("inverters", "sam-library-cec-inverters-2019-03-05.csv", 100)
    rows = []
    for i in range(600):
        number = i % 100
        m = inverters.iloc[:, number]
        power = random.choice([0.0, random.uniform(0, 0.03), random.uniform(0, 1.3)], p=[0.1, 0.2, 0.7]) * m["Pdco"]
        first, second = random.uniform(0.7, 1.3, 2) * m["Vdco"]
        part = random.uniform(0, 1) * power
        two = inverter.sandia_multi((first, second), (part, power - part), m) if power > 0 else -abs(m["Pnt"])
        rows.append((number, first, second, part, power, inverter.sandia(first, power, m), two))
    write("sandia_inverter", **dict(zip("inverter first second part power one two".split(), zip(*rows))))

    modules = sample("sandia_modules", "sam-library-sandia-modules-2015-6-30.csv", 80)
    rows = []
    for i in range(480):
        number = i % 80
        m = modules.iloc[:, number].copy()
        m["Mbvoc"], m["Mbvmp"] = random.uniform(-0.2, 0.2, 2)  # they are 0 in most of the list
        light, cell = random.choice([0.0, random.uniform(0, 1300)], p=[0.05, 0.95]), random.uniform(-30, 90)
        mass, aoi = random.uniform(0.6, 30), random.uniform(0, 90)
        p = pvsystem.sapm(light, cell, m)
        rows.append((number, m["Mbvoc"], m["Mbvmp"], light, cell, p["i_sc"], p["v_oc"], p["i_mp"], p["v_mp"], p["p_mp"], mass, spectrum.spectral_factor_sapm(mass, m),
                     aoi, iam.sapm(aoi, m), temperature.sapm_cell(light, 20, 3, m["A"], m["B"], m["DTC"])))
    write("sandia_module", **dict(zip("module open_dim dim light cell isc voc imp vmp pmp mass spectrum aoi cover warmth".split(), zip(*rows))))

    # A whole system: a roof to the south-east and one to the south-west at one inverter.
    location = Location(35.05, -106.54, altitude=1660)
    times = pd.DatetimeIndex([pd.Timestamp(2027, month, 15, hour, 30, tz="UTC") for month in range(1, 13) for hour in range(24)])
    ghi = (location.get_clearsky(times, model="haurwitz")["ghi"] * random.uniform(0.1, 1.0, len(times))).clip(lower=0)
    air = random.uniform(-10, 38, len(times))
    parts = irradiance.erbs(ghi, location.get_solarposition(times, temperature=air)["zenith"], times)
    weather = pd.DataFrame({"ghi": ghi, "dni": parts["dni"], "dhi": parts["dhi"], "temp_air": air,
                            "wind_speed": random.uniform(0, 12, len(times))}, index=times)
    module = modules.iloc[:, 5]
    size = float(module["Impo"] * module["Vmpo"])
    # The inverter of the sample whose voltage and power suit two strings best.
    fit = np.abs(np.log(inverters.loc["Pdco"].astype(float) / (24 * size)))
    chosen = int(np.argmin(fit.to_numpy()))
    big = inverters.iloc[:, chosen]
    series = max(1, round(float(big["Vdco"]) / float(module["Vmpo"])))
    arrays = [pvsystem.Array(pvsystem.FixedMount(20, azimuth), albedo=0.2, module_parameters=module, modules_per_string=series, strings=strings,
                             temperature_model_parameters={"a": module["A"], "b": module["B"], "deltaT": module["DTC"]})
              for azimuth, strings in ((135, 2), (225, 1))]
    run = ModelChain.with_sapm(pvsystem.PVSystem(arrays=arrays, inverter_parameters=big), location).run_model(weather).results
    print(f"sandia system: inverter {chosen}, {series} in series, {float(big['Paco']):.0f} W")
    write("sandia_system", unix=times.as_unit("s").asi8, **weather, inverter=np.full(len(times), chosen), series=np.full(len(times), series),
          first_power=run.dc[0]["p_mp"], first_voltage=run.dc[0]["v_mp"], second_power=run.dc[1]["p_mp"], ac=run.ac)


def covers():
    angles = np.linspace(0, 90, 181)
    write("covers", aoi=angles, schlick=iam.schlick(angles), measured=iam.interp(angles, [0, 30, 60, 75, 90], [1.0, 0.99, 0.93, 0.72, 0.0]))
    tilts = np.concatenate([np.arange(0, 181, 5.0), random.uniform(0, 180, 40)])
    glass, simple = iam.marion_diffuse("physical", tilts), iam.marion_diffuse("ashrae", tilts, b=0.05)
    write("diffuse", tilt=tilts, glass_sky=glass["sky"], glass_ground=glass["ground"], ashrae_sky=simple["sky"], ashrae_ground=simple["ground"])


def colours():
    n = 400
    c = dict(mass=random.uniform(0.3, 15, n), water=random.uniform(0.02, 8, n), air=random.uniform(-30, 45, n), humidity=random.uniform(1, 100, n))
    for kind in ("cdte", "monosi", "polysi", "cigs", "asi"):
        c[kind] = spectrum.spectral_factor_firstsolar(c["water"], c["mass"], kind)
    c["from_humidity"] = atmosphere.gueymard94_pw(c["air"], c["humidity"])
    write("spectrum", **c)


def clear():
    """Skies without clouds."""
    n = 600
    c = dict(zenith=mixed(0, 95, n, 0, 85, 89.9, 90, 90.01), altitude=random.uniform(-100, 4500, n), turbidity=random.uniform(1.5, 8, n),
             extra=random.uniform(1320, 1415, n), water=random.uniform(0.1, 8, n), depth=mixed(0.0, 0.5, n, 0, 0.02), exponent=random.uniform(0.3, 2, n),
             albedo=random.uniform(0, 0.9, n))
    pressure = atmosphere.alt2pres(c["altitude"])
    airmass = atmosphere.get_relative_airmass(c["zenith"])
    absolute = atmosphere.get_absolute_airmass(airmass, pressure)
    depth = {w: atmosphere.angstrom_aod_at_lambda(c["depth"], 500, c["exponent"], w) for w in (380, 500, 700)}
    results = dict(
        ineichen=clearsky.ineichen(c["zenith"], absolute, c["turbidity"], c["altitude"], c["extra"]),
        solis=clearsky.simplified_solis(90 - c["zenith"], depth[700], c["water"], pressure, c["extra"]),
        bird=clearsky.bird(c["zenith"], airmass, depth[380], depth[500], c["water"], pressure=pressure, dni_extra=c["extra"], albedo=c["albedo"]))
    c["pressure"] = pressure
    for name, light in results.items():
        for part in ("ghi", "dni", "dhi"):
            c[f"{name}_{part}"] = light[part]
    c["haurwitz"] = clearsky.haurwitz(pd.Series(c["zenith"]))["ghi"]
    c["mass"] = random.uniform(0.7, 10, n)
    c["linke"] = atmosphere.kasten96_lt(c["mass"], c["water"], atmosphere.bird_hulstrom80_aod_bb(depth[380], depth[500]))
    write("clear", **c)

    # The turbidity of Madrid in the world map of pvlib, for each month and then for days.
    times = pd.date_range("2027-01-01 07:00", "2028-12-31 07:00", freq="D", tz="UTC")
    monthly = clearsky.lookup_linke_turbidity(pd.DatetimeIndex([f"2027-{m:02d}-10" for m in range(1, 13)]), 40.4, -3.7, interp_turbidity=False)
    write("turbidity_months", turbidity=monthly)
    write("turbidity", unix=times.as_unit("s").asi8, turbidity=clearsky.lookup_linke_turbidity(times, 40.4, -3.7))


def sunrise():
    n = 800
    days = pd.DatetimeIndex(pd.Timestamp("2000-01-01", tz="UTC") + pd.to_timedelta(random.integers(0, 365 * 60, n), unit="D"))
    latitude = mixed(-89, 89, n, 0, 23.4, 66)
    c = dict(unix=days.as_unit("s").asi8, latitude=latitude, longitude=random.uniform(-170, 170, n), sunrise=[], noon=[], sunset=[])
    for day, lat, lon in zip(days, c["latitude"], c["longitude"]):
        row = solarposition.sun_rise_set_transit_spa(pd.DatetimeIndex([day]), lat, lon, delta_t=67.0).iloc[0]
        for name, key in (("sunrise", "sunrise"), ("noon", "transit"), ("sunset", "sunset")):
            c[name].append(np.nan if pd.isna(row[key]) else row[key].timestamp())
    write("sunrise", **c)


def splits():
    """More ways to split the global light."""
    n = 800
    ghi, zenith = mixed(0, 1300, n, 0, 0), mixed(0, 95, n, 0, 87, 87.01, 90)
    times = pd.DatetimeIndex(pd.Timestamp("2027-01-01", tz="UTC") + pd.to_timedelta(random.integers(0, 8760, n), unit="h"))
    c = dict(unix=times.as_unit("s").asi8, ghi=ghi, zenith=zenith, extra=irradiance.get_extra_radiation(times))
    for name in ("erbs_driesse", "orgill_hollands", "boland", "louche"):
        light = getattr(irradiance, name)(ghi, zenith, times)
        c[f"{name}_dni"], c[f"{name}_dhi"] = light["dni"].to_numpy(), light["dhi"].to_numpy()
    c["disc_dni"] = irradiance.disc(ghi, zenith, times, pressure=93000.0)["dni"].to_numpy()
    write("splits", **c)

    # Series of days with clouds that come and go.
    location = Location(52.2, 21.0)
    times = pd.date_range("2027-03-01 00:30", periods=60 * 24, freq="h", tz="UTC")
    zenith = location.get_solarposition(times)["zenith"]
    ghi = clearsky.haurwitz(zenith)["ghi"] * random.uniform(0.05, 1.2, len(times)).round(random.integers(1, 3))
    dew = pd.Series(random.uniform(-15, 28, len(times)), index=times)
    write("series", unix=times.as_unit("s").asi8, ghi=ghi, zenith=zenith, dew=dew,
          dni_alone=irradiance.dirint(ghi, zenith, times, pressure=99000.0, use_delta_kt_prime=False),
          dni=irradiance.dirint(ghi, zenith, times, pressure=99000.0), dni_dew=irradiance.dirint(ghi, zenith, times, pressure=99000.0, temp_dew=dew))


def sensor():
    """The smooth sky model of Perez and Driesse, and the way back from a sensor on a panel."""
    n = 1200
    c = dict(zenith=mixed(0, 100, n, 0, 85, 89.99, 90, 90.01), sun_azimuth=random.uniform(0, 360, n), tilt=mixed(0, 180, n, 0, 90, 180),
             azimuth=random.uniform(0, 360, n), dhi=mixed(0.0, 500, n, 0), dni=mixed(0, 1000, n, *([0] * 100)), extra=random.uniform(1320, 1415, n))
    c["dhi"] = np.where(random.random(n) < 0.5, c["dhi"] * 0.1, c["dhi"])
    sky = irradiance.perez_driesse(c["tilt"], c["azimuth"], c["dhi"], c["dni"], c["extra"], c["zenith"], c["sun_azimuth"], return_components=True)
    c.update(total=sky["poa_sky_diffuse"], even=sky["poa_isotropic"], around=sky["poa_circumsolar"], horizon=sky["poa_horizon"])
    write("smooth", **c)

    n = 300
    c = dict(zenith=random.uniform(0, 80, n), sun_azimuth=random.uniform(90, 270, n), tilt=random.uniform(0, 60, n), azimuth=random.uniform(90, 270, n),
             ghi=random.uniform(5, 1000, n), extra=random.uniform(1320, 1415, n), albedo=random.uniform(0, 0.6, n))
    c["ghi"] = np.minimum(c["ghi"], c["extra"] * np.cos(np.radians(c["zenith"])))
    airmass = atmosphere.get_relative_airmass(c["zenith"])
    c["measured"] = irradiance._poa_from_ghi(c["tilt"], c["azimuth"], c["zenith"], c["sun_azimuth"], c["ghi"], c["extra"], airmass, c["albedo"])
    c["found"] = irradiance.ghi_from_poa_driesse_2024(c["tilt"], c["azimuth"], c["zenith"], c["sun_azimuth"], c["measured"], c["extra"], airmass, c["albedo"], xtol=1e-7)
    write("sensor", **c)


def snow_and_dirt():
    n = 1500
    times = pd.date_range("2027-01-05 00:30", periods=n, freq="30min", tz="UTC")
    fall = pd.Series(np.where(random.random(n) < 0.03, random.uniform(0, 3, n), 0.0), index=times)
    depth = pd.Series(random.uniform(0, 1.6, n // 50).repeat(50) + 0.2, index=times)
    light, air = pd.Series(random.uniform(0, 500, n), index=times), pd.Series(random.uniform(-9, 4, n), index=times)
    c = dict(unix=times.as_unit("s").asi8, fall=fall, depth=depth, light=light, air=air,
             cover=snow.coverage_nrel(fall, light, air, 35, initial_coverage=0.4),
             cover_depth=snow.coverage_nrel(fall, light, air, 20, snow_depth=depth, threshold_snowfall=0.8, threshold_depth=0.7))
    c["loss"] = snow.dc_loss_nrel(c["cover"], 3)
    write("snow", **c)

    m = dict(fall=random.uniform(0, 90, 12).round(1), events=random.integers(0, 9, 12), humidity=random.uniform(40, 95, 12),
             air=random.uniform(-15, 12, 12), light=random.uniform(2e4, 1.6e5, 12))
    m["loss"] = snow.loss_townsend(m["fall"], m["events"], 25, m["humidity"], m["air"], m["light"], 3.2, 0.7, string_factor=0.75)
    write("snow_months", **m)

    times = pd.date_range("2027-04-01", periods=24 * 100, freq="h", tz="UTC")
    n = len(times)
    rain = pd.Series(np.where(random.random(n) < 0.02, random.uniform(0, 9, n), 0.0), index=times)
    fine = random.uniform(1, 80, n)
    coarse = fine * random.uniform(0.9, 3, n)
    washed = [times[700], times[1900]]
    write("dirt", unix=times.as_unit("s").asi8, rain=rain, fine=fine, coarse=coarse,
          settling=1 - soiling.hsu(rain, 1.5, 22, fine * 1e-6, coarse * 1e-6),
          settling_long=1 - soiling.hsu(rain, 7, 0, fine * 1e-6, coarse * 1e-6, depo_veloc={"2_5": 0.002, "10": 0.007}, rain_accum_period=pd.Timedelta("5h")),
          steady=soiling.kimber(rain, manual_wash_dates=washed, initial_soiling=0.01),
          steady_fast=soiling.kimber(rain, cleaning_threshold=8, soiling_loss_rate=0.02, grace_period=3, max_soiling=0.1, rain_accum_period=8))


def heat():
    n = 500
    c = dict(light=mixed(0, 1300, n, 0), air=random.uniform(-35, 50, n), wind=mixed(0, 25, n, 0), infrared=random.uniform(100, 480, n), storeys=random.integers(1, 3, n),
             gap=mixed(-1, 6, n, 0, 0.5, 1.5, 2.5, 3.5))
    c["sky"] = temperature.faiman_rad(c["light"], c["air"], c["wind"], c["infrared"], u0=27, u1=5, sky_view=0.9, emissivity=0.8)
    c["roof"] = [temperature.noct_sam(l, a, w, 46, 0.19, array_height=s, mount_standoff=np.array(g)) for l, a, w, s, g in
                 zip(c["light"], c["air"], c["wind"], c["storeys"], c["gap"])]
    c["at_height"] = atmosphere.windspeed_powerlaw(c["wind"], 10, 3, exponent=0.2)
    cell = random.uniform(-20, 80, n)
    c["cell"] = cell
    for kind in ("csi", "cis", "cdte"):
        c[f"huld_{kind}"] = pvarray.huld(c["light"], cell, 5000, cell_type=kind)
    c["adr"] = pvarray.pvefficiency_adr(c["light"], cell, 0.98, -5.8, 0.021, 0.04, 0.08) * c["light"] / 1000 * 5000
    c["power"] = mixed(-0.01, 1.3, n, 0) * 50000
    c["transformer"] = transformer.simple_efficiency(c["power"], 0.003, 0.012, 50000)
    c["elevation"] = mixed(-20, 90, n, 0, 90)
    c["water"] = albedo.inland_water_dvoracek(c["elevation"], "clear_water_ripples_up_to_2.5cm")
    write("heat", **c)

    times = pd.date_range("2027-06-01", periods=24 * 12, freq="5min", tz="UTC")
    n = len(times)
    light, wind = pd.Series(random.uniform(0, 1100, n), index=times), pd.Series(random.uniform(0, 9, n), index=times)
    air = pd.Series(random.uniform(5, 35, n), index=times)
    cells = temperature.faiman(light, air, wind)
    write("slow", unix=times.as_unit("s").asi8, light=light, air=air, wind=wind, cell=cells, smooth=temperature.prilliman(cells, wind, 14.0),
          smooth_15=temperature.prilliman(cells.set_axis(pd.date_range("2027-06-01", periods=n, freq="15min", tz="UTC")), wind),
          rack=temperature.fuentes(light, air, wind, 45, surface_tilt=25),
          roof=temperature.fuentes(light.set_axis(times.shift(0)), air, wind, 52, module_height=8, wind_height=10, emissivity=0.8, absorption=0.9,
                                   surface_tilt=60, module_width=1.0, module_length=1.7))


def partly():
    """Strings whose cell groups get different light. pvlib has only the diode, so the strings are added up here on fine grids."""
    modules = pvsystem.retrieve_sam(path=str(OUT / "modules.csv"))
    rows = []
    for i in range(200):
        number = int(random.integers(modules.shape[1]))
        m = modules.iloc[:, number]
        series, parallel, cell = int(random.integers(2, 21)), int(random.integers(1, 4)), random.uniform(-10, 70)
        full = random.uniform(300, 1100)
        light = [full, full * random.uniform(0.4, 0.8), full * random.uniform(0.05, 0.3), 0.0]
        diodes = [pvsystem.calcparams_cec(max(e, 1e-9), cell, m["alpha_sc"], m["a_ref"], m["I_L_ref"], m["I_o_ref"], m["R_sh_ref"], m["R_s"], m["Adjust"])
                  for e in light]
        cable = random.choice([0.0, random.uniform(0, 1.5)])
        current = np.concatenate([np.linspace(0, diodes[0][0] * 1.02, 40001)])
        group = []
        for e, d in zip(light, diodes):
            v = pvsystem.v_from_i(current, *d) / 3 if e > 0 else np.full_like(current, -0.5)
            group.append(np.maximum(np.nan_to_num(v, nan=-0.5), -0.5))
        counts, curves = [], []
        for string in range(3):
            left, count = series * 3, [0, 0, 0, 0]
            if string < parallel:
                for k in (1, 2, 3):
                    count[k] = int(random.integers(0, left // 2 + 1)) * int(random.random() < 0.6)
                    left -= count[k]
                count[0] = left
                curves.append(sum(c * g for c, g in zip(count, group)) - cable * current)
            counts += count
        voltage = np.linspace(0, max(c[0] for c in curves), 40001)
        total = sum(np.interp(voltage, c[::-1], current[::-1], right=0.0) for c in curves)
        power = voltage * total
        limited = np.where((voltage >= 0.5 * voltage[-1]) & (voltage <= 0.7 * voltage[-1]), power, 0)
        rows.append((number, cell, series, parallel, cable, *light, *counts, power.max(), 0.5 * voltage[-1], 0.7 * voltage[-1], limited.max()))
    names = "module cell series parallel cable light0 light1 light2 light3".split() + [f"n{s}{k}" for s in range(3) for k in range(4)]
    write("mixed", **dict(zip(names + "power low high limited".split(), zip(*rows))))


def lifetime():
    """The energy of 25 years by a million made-up lives of a plant, with the uncertainties of table 15 of IEA-PVPS T13-12.

    The columns with "added" add the differences up, as the usual formulas for P90 do. The others multiply them, as in a
    real plant.
    """
    ways, years, chances = 1_000_000, 25, (50, 75, 90, 95, 99)
    steady = (2.5, 0.5, 2, 0.5, 0.5, 2, 0.5, 1.9, 1, 0.5, 0.5, 1.5, 0.5, 0.5)
    expected = 1000 * (1 - 0.006 * (np.arange(years) + 0.5))
    lives = np.random.default_rng(7)
    added, share = np.zeros(ways), np.ones(ways)
    for s in steady:
        off = s / 100 * lives.standard_normal(ways)
        added += off
        share *= 1 + off
    slope = expected[0] * (0.5 * lives.standard_normal(ways) + 0.3 * lives.standard_normal(ways)) / 100
    totals, rows = [np.zeros(ways), np.zeros(ways)], []
    for year in range(years):
        weather, change = 0.049 * lives.standard_normal(ways), slope * (year + 0.5)
        energies = expected[year] * (1 + added + weather) + change, (expected[year] + change) * share * (1 + weather)
        for total, energy in zip(totals, energies):
            total += energy
        found = [np.percentile(v, [100 - c for c in chances]) for v in (*energies, *totals)]
        rows += [(year + 1, expected[year], c, stats.norm.ppf(c / 100), *(f[i] for f in found)) for i, c in enumerate(chances)]
    write("lifetime", **dict(zip("year expected chance deviations one_added one total_added total".split(), zip(*rows))))


def files():
    """The head, two winter days, a summer day and the last day of weather files. The PVGIS files come from the tests of pvlib (its source)."""
    if "PVLIB_TESTS" not in os.environ:
        print("files: skipped, PVLIB_TESTS is not set to the tests in the source of pvlib")
        return
    data, tests = MODULES.parent, pathlib.Path(os.environ["PVLIB_TESTS"]) / "data"
    typical = "tmy_45.000_8.000_2005_2023"
    for name, source, head in (("typical.tmy3", data / "723170TYA.CSV", 2), ("cold.tmy3", data / "703165TY.csv", 2), ("typical.epw", tests / f"{typical}.epw", 8),
                               ("typical.pvgis", tests / f"{typical}.csv", 18)):
        lines = source.read_text(encoding="utf-8", errors="replace").splitlines()
        hours, rest = lines[head:head + 8760], lines[head + 8760:]
        chosen = hours[:48] + hours[4968:4992] + hours[-24:]
        (OUT / name).write_text("\n".join(lines[:head] + chosen + rest) + "\n", encoding="utf-8")
        table = iotools.read_epw(OUT / name)[0] if name.endswith("epw") else iotools.read_tmy3(OUT / name)[0] if name.endswith("tmy3") else iotools.read_pvgis_tmy(source)[0]
        if name.endswith("pvgis"):
            table = pd.concat([table.iloc[:48], table.iloc[4968:4992], table.iloc[-24:]])
        infrared = next((table[c] for c in ("ghi_infrared", "IR(h)") if c in table), np.zeros(len(table)))
        write(name.replace(".", "_"), unix=table.index.as_unit("s").asi8, ghi=table["ghi"], dni=table["dni"], dhi=table["dhi"], air=table["temp_air"], wind=table["wind_speed"],
              infrared=infrared, water=table.get("precipitable_water", np.zeros(len(table))), humidity=table["relative_humidity"],
              albedo=table.get("albedo", np.zeros(len(table))), rain=table.get("Lprecip depth (mm)", np.zeros(len(table))))


def components():
    """The invented PAN and OND file: what pvlib reads from them, and their curves. With the source of pvlib, the same for its two real files.
    Those stay on this computer, in testdata/local, where the Go tests find them."""
    component_tables("")
    if "PVLIB_TESTS" not in os.environ:
        print("components: only the invented files, PVLIB_TESTS is not set to the tests in the source of pvlib")
        return
    tests = pathlib.Path(os.environ["PVLIB_TESTS"]) / "data"
    (OUT / "local").mkdir(exist_ok=True)
    for name, source in (("module.pan", "ET-M772BH550GL.PAN"), ("inverter.ond", "CPS SCH275KTL-DO-US-800-250kW_275kVA_1.OND")):
        shutil.copyfile(tests / source, OUT / "local" / name)
    component_tables("local/")


def component_tables(folder):
    read = {}
    for name in ("module.pan", "inverter.ond"):
        read[name] = iotools.read_panond(OUT / f"{folder}{name}", encoding="utf-8-sig")
        (OUT / f"{folder}{name.replace('.', '_')}.json").write_text(json.dumps(read[name], indent=1) + "\n", encoding="utf-8")

    m, n = read["module.pan"]["PVObject_"], 300
    # The curve goes through the short circuit and the open circuit: two linear equations for the light and the saturation current.
    thermal = m["Gamma"] * 8.617333262e-05 * 298.15 * m["NCelS"]
    light, saturation = np.linalg.solve([[1, -np.expm1(m["Isc"] * m["RSerie"] / thermal)], [1, -np.expm1(m["Voc"] / thermal)]],
                                        [m["Isc"] * (1 + m["RSerie"] / m["RShunt"]), m["Voc"] / m["RShunt"]])
    irradiance_, cell = mixed(1, 1300, n, 1000, 1000, 200), mixed(-30, 90, n, 25, 50, 25)
    values = pvsystem.calcparams_pvsyst(irradiance_, cell, alpha_sc=m["muISC"] / 1000, gamma_ref=m["Gamma"], mu_gamma=m["muGamma"], I_L_ref=light, I_o_ref=saturation,
                                        R_sh_ref=m["RShunt"], R_sh_0=m["Rp_0"], R_s=m["RSerie"], cells_in_series=m["NCelS"], R_sh_exp=m["Rp_Exp"], EgRef=1.12)
    best = pvsystem.singlediode(*values)
    write(f"{folder}module_pan", irradiance=irradiance_, cell=cell, power=best["p_mp"], short=best["i_sc"], open=best["v_oc"])

    i, n = read["inverter.ond"]["PVObject_"], 500
    c = i["Converter"]
    points = [np.array([c[f"ProfilPIOV{k}"][f"Point_{j + 1}"] for j in range(c[f"ProfilPIOV{k}"]["NPtsEff"])]) for k in (1, 2, 3)]
    volts, start, most = np.array(c["VNomEff"][:3]), c["PSeuil"], min(p[-1, 0] for p in points)

    def output(total, voltage):
        """The three curves at the power, and the parabola through them at the voltage."""
        at = np.array([np.interp(total, p[:, 0], p[:, 1]) for p in points])
        return np.array([interpolate.interp1d(volts, at[:, k], kind="quadratic")(np.clip(v, volts[0], volts[-1])) for k, v in enumerate(voltage)])

    warm = np.array([c["TPMax"], c["TPNom"], c["TPLim1"], c["TPLimAbs"]])
    total, share = mixed(0, most, n, 0, start - 1, start, points[1][1, 0], points[1][-2, 0], most), mixed(0, 1, n, 0, 1)
    first, second = mixed(volts[0] * 0.6, volts[-1] * 1.2, n, *volts), mixed(volts[0] * 0.6, volts[-1] * 1.2, n)
    air = mixed(-20, 70, n, *warm, *((warm[1:] + warm[:-1]) / 2), 65)
    ac = share * output(total, first) + (1 - share) * output(total, second)
    limit = np.interp(air, warm, np.array([c["PMaxOUT"], c["PNomConv"], c["PLim1"], c["PLimAbs"]]) * 1000)
    ac = np.where(total < start, -i["Night_Loss"], np.minimum(ac, limit))
    write(f"{folder}inverter_ond", total=total, share=share, first=first, second=second, air=air, ac=ac)


if __name__ == "__main__":
    assert pvlib.__version__ == "0.16.2", pvlib.__version__
    OUT.mkdir(exist_ok=True)
    chosen = sys.argv[1:]
    for make in () if chosen else (sun, panel, split, cover, heating, power, chain, curve, fit, strings):
        make()  # these share one series of random numbers, so they only run together
    for number, make in enumerate((tracker, rows, ground, field, back, sandia, covers, colours, clear, sunrise, splits, sensor, snow_and_dirt, heat, partly, files, lifetime, components)):
        if not chosen or make.__name__ in chosen:
            random = np.random.default_rng([20261228, number])
            make()
