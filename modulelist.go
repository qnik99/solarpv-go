package solarpv

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
)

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

// ReadCECModules reads the list of modules that the System Advisor Model (SAM) of
// NREL uses: a CSV file with the names of the columns in the first line, and the
// units and other names in the next two. The list is not part of this package.
func ReadCECModules(from io.Reader) ([]ListedModule, error) {
	reader := csv.NewReader(from)
	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("module list: %w", err)
	}
	column := map[string]int{}
	for i, name := range header {
		column[name] = i
	}
	for _, name := range [...]string{"Name", "Technology", "Bifacial", "A_c", "I_sc_ref", "V_oc_ref", "I_mp_ref", "V_mp_ref",
		"alpha_sc", "beta_oc", "T_NOCT", "a_ref", "I_L_ref", "I_o_ref", "R_s", "R_sh_ref", "Adjust"} {
		if _, found := column[name]; !found {
			return nil, fmt.Errorf("module list: no column %q", name)
		}
	}
	for range 2 { // the units, and the names inside SAM
		if _, err := reader.Read(); err != nil {
			return nil, fmt.Errorf("module list: %w", err)
		}
	}
	var modules []ListedModule
	for {
		line, err := reader.Read()
		if errors.Is(err, io.EOF) {
			return modules, nil
		}
		if err != nil {
			return nil, fmt.Errorf("module list: %w", err)
		}
		var wrong error
		number := func(name string) float64 {
			value, err := strconv.ParseFloat(line[column[name]], 64)
			if err != nil && wrong == nil {
				wrong = fmt.Errorf("%s: %w", name, err)
			}
			return value
		}
		m := ListedModule{
			Name: line[column["Name"]], Technology: line[column["Technology"]], Bifacial: line[column["Bifacial"]] == "1",
			Area: number("A_c"), NominalTemperature: number("T_NOCT"),
			Datasheet: Datasheet{
				MaxPower:    Point{Voltage: number("V_mp_ref"), Current: number("I_mp_ref")},
				OpenCircuit: number("V_oc_ref"), ShortCircuit: number("I_sc_ref"),
			},
			Module: CECModule{Light: number("I_L_ref"), Saturation: number("I_o_ref"), Series: number("R_s"),
				Shunt: number("R_sh_ref"), Thermal: number("a_ref"), LightChange: number("alpha_sc"), Adjust: number("Adjust")},
		}
		m.Datasheet.CurrentChange = number("alpha_sc") / m.Datasheet.ShortCircuit
		m.Datasheet.VoltageChange = number("beta_oc") / m.Datasheet.OpenCircuit
		if wrong != nil {
			row, _ := reader.FieldPos(0)
			return nil, fmt.Errorf("module list, line %d: %w", row, wrong)
		}
		modules = append(modules, m)
	}
}
