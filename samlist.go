package solarpv

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
)

// The lists of the System Advisor Model (SAM) of NREL are CSV files with the names
// of the columns in the first line, and the units and other names in the next two.
// They are not part of this package. pvlib python and SAM come with them.

// samLine is one line of a list. The first wrong number stays in wrong.
type samLine struct {
	column map[string]int
	fields []string
	wrong  error
}

func (l *samLine) text(name string) string { return l.fields[l.column[name]] }

// number is not a number when the field is empty.
func (l *samLine) number(name string) float64 {
	if l.text(name) == "" {
		return math.NaN()
	}
	value, err := strconv.ParseFloat(l.text(name), 64)
	if err != nil && l.wrong == nil {
		l.wrong = fmt.Errorf("%s: %w", name, err)
	}
	return value
}

// readSAM reads a list and makes one item of each line.
func readSAM[T any](from io.Reader, list string, columns []string, item func(*samLine) T) ([]T, error) {
	reader := csv.NewReader(from)
	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", list, err)
	}
	line := samLine{column: map[string]int{}}
	for i, name := range header {
		line.column[name] = i
	}
	for _, name := range columns {
		if _, found := line.column[name]; !found {
			return nil, fmt.Errorf("%s: no column %q", list, name)
		}
	}
	for range 2 { // the units, and the names inside SAM
		if _, err := reader.Read(); err != nil {
			return nil, fmt.Errorf("%s: %w", list, err)
		}
	}
	var items []T
	for {
		line.fields, err = reader.Read()
		if errors.Is(err, io.EOF) {
			return items, nil
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", list, err)
		}
		made := item(&line)
		if line.wrong != nil {
			row, _ := reader.FieldPos(0)
			return nil, fmt.Errorf("%s, line %d: %w", list, row, line.wrong)
		}
		items = append(items, made)
	}
}

// ListedModule is a module of the list of the California Energy Commission.
type ListedModule struct {
	Name               string // the maker and the type
	Technology         string // for example Mono-c-Si
	Bifacial           bool
	Area               float64 // m²
	NominalTemperature float64 // nominal operating cell temperature, °C
	Datasheet          Datasheet
	Module             CECModule
}

// ReadCECModules reads the module list of the California Energy Commission.
func ReadCECModules(from io.Reader) ([]ListedModule, error) {
	return readSAM(from, "module list", []string{"Name", "Technology", "Bifacial", "A_c", "I_sc_ref", "V_oc_ref", "I_mp_ref",
		"V_mp_ref", "alpha_sc", "beta_oc", "T_NOCT", "a_ref", "I_L_ref", "I_o_ref", "R_s", "R_sh_ref", "Adjust"},
		func(l *samLine) ListedModule {
			short, open := l.number("I_sc_ref"), l.number("V_oc_ref")
			return ListedModule{
				Name: l.text("Name"), Technology: l.text("Technology"), Bifacial: l.text("Bifacial") == "1",
				Area: l.number("A_c"), NominalTemperature: l.number("T_NOCT"),
				Datasheet: Datasheet{
					MaxPower:    Point{Voltage: l.number("V_mp_ref"), Current: l.number("I_mp_ref")},
					OpenCircuit: open, ShortCircuit: short,
					CurrentChange: l.number("alpha_sc") / short, VoltageChange: l.number("beta_oc") / open,
				},
				Module: CECModule{Light: l.number("I_L_ref"), Saturation: l.number("I_o_ref"), Series: l.number("R_s"),
					Shunt: l.number("R_sh_ref"), Thermal: l.number("a_ref"), LightChange: l.number("alpha_sc"), Adjust: l.number("Adjust")},
			}
		})
}

// ListedInverter is an inverter of the list of the California Energy Commission.
type ListedInverter struct {
	Name      string  // the maker, the type and the voltage of the grid
	ACVoltage float64 // V
	Inverter  SandiaInverter
	Input     Input
}

// ReadCECInverters reads the inverter list of the California Energy Commission.
func ReadCECInverters(from io.Reader) ([]ListedInverter, error) {
	return readSAM(from, "inverter list", []string{"Name", "Vac", "Pso", "Paco", "Pdco", "Vdco", "C0", "C1", "C2", "C3", "Pnt",
		"Vdcmax", "Idcmax", "Mppt_low", "Mppt_high"},
		func(l *samLine) ListedInverter {
			return ListedInverter{
				Name: l.text("Name"), ACVoltage: l.number("Vac"),
				Inverter: SandiaInverter{ACLimit: l.number("Paco"), DCLimit: l.number("Pdco"), Voltage: l.number("Vdco"), Start: l.number("Pso"),
					Night: l.number("Pnt"), C0: l.number("C0"), C1: l.number("C1"), C2: l.number("C2"), C3: l.number("C3")},
				Input: Input{MaxVoltage: l.number("Vdcmax"), TrackLow: l.number("Mppt_low"), TrackHigh: l.number("Mppt_high"), MaxCurrent: l.number("Idcmax")},
			}
		})
}

// ListedSandiaModule is a module of the list of the Sandia laboratories, with all
// models of one [Array].
type ListedSandiaModule struct {
	Name     string  // with the year of the measurements
	Material string  // for example mc-Si
	Area     float64 // m²
	Module   SandiaModule
	Cover    SandiaCover
	Spectrum SandiaSpectrum
	Heating  SandiaHeating // on an open rack
}

// ReadSandiaModules reads the module list of the Sandia laboratories.
func ReadSandiaModules(from io.Reader) ([]ListedSandiaModule, error) {
	return readSAM(from, "Sandia module list", []string{"Name", "Area", "Material", "Cells in Series", "Isco", "Voco", "Impo", "Vmpo",
		"Aisc", "Aimp", "C0", "C1", "Bvoco", "Mbvoc", "Bvmpo", "Mbvmp", "N", "C2", "C3", "A0", "A1", "A2", "A3", "A4", "B0", "B1", "B2",
		"B3", "B4", "B5", "DTC", "FD", "A", "B"},
		func(l *samLine) ListedSandiaModule {
			return ListedSandiaModule{
				Name: l.text("Name"), Material: l.text("Material"), Area: l.number("Area"),
				Module: SandiaModule{
					ShortCircuit: l.number("Isco"), OpenCircuit: l.number("Voco"), MaxPower: Point{Voltage: l.number("Vmpo"), Current: l.number("Impo")},
					ShortCircuitChange: l.number("Aisc"), CurrentChange: l.number("Aimp"),
					OpenCircuitChange: l.number("Bvoco"), OpenCircuitDim: l.number("Mbvoc"), VoltageChange: l.number("Bvmpo"), VoltageDim: l.number("Mbvmp"),
					Cells: int(l.number("Cells in Series")), Ideality: l.number("N"),
					C0: l.number("C0"), C1: l.number("C1"), C2: l.number("C2"), C3: l.number("C3"),
				},
				Cover:    SandiaCover{l.number("B0"), l.number("B1"), l.number("B2"), l.number("B3"), l.number("B4"), l.number("B5")},
				Spectrum: SandiaSpectrum{l.number("A0"), l.number("A1"), l.number("A2"), l.number("A3"), l.number("A4")},
				Heating:  SandiaHeating{A: l.number("A"), B: l.number("B"), Step: l.number("DTC")},
			}
		})
}
