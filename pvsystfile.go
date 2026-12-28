package solarpv

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ModuleFile is a module from a PAN file of PVsyst.
type ModuleFile struct {
	Name          string  // the maker and the type
	Technology    string  // as PVsyst writes it, for example mtSiMono
	Width, Height float64 // m
	Groups        int     // groups of cells with a bypass diode, for [Layout]
	MaxVoltage    float64 // V that a string may never pass, 0 when not known
	Bifacial      float64 // share of the back of double-sided panels, for [Back]
	Datasheet     Datasheet
	// PowerChange is the change of the power for each °C on the data sheet, as a share.
	// The values of a file do not always give it, see [PVsystModule.WithPowerChange].
	// It is 0 when not known.
	PowerChange float64
	Module      PVsystModule
	Cover       Cover // the profile of the file, or the glass that it names
}

// InverterFile is an inverter from an OND file of PVsyst.
type InverterFile struct {
	Name       string  // the maker and the type
	ACVoltage  float64 // V
	Trackers   int     // inputs with a tracker of their own
	Inverter   CurveInverter
	MaxVoltage float64 // V that the strings may never pass
	TrackLow   float64 // V from which it finds the maximum power
	TrackHigh  float64 // V up to which it finds the maximum power
	MaxCurrent float64 // A of DC for the whole inverter
}

// Input is the input for strings that share some of the trackers. Each tracker takes its
// part of the current.
func (f InverterFile) Input(trackers int) Input {
	return Input{MaxVoltage: f.MaxVoltage, TrackLow: f.TrackLow, TrackHigh: f.TrackHigh,
		MaxCurrent: f.MaxCurrent * float64(trackers) / float64(f.Trackers)}
}

// component is one level of a PAN or OND file: names with values, and names with a level
// of their own. Such a name can have a value too.
type component struct {
	values map[string]string
	inside map[string]*component
}

func newComponent() *component {
	return &component{values: map[string]string{}, inside: map[string]*component{}}
}

// readComponent reads the levels from the spaces at the start of the lines, two for each.
func readComponent(from io.Reader) (*component, error) {
	text, err := io.ReadAll(from)
	if err != nil {
		return nil, err
	}
	text = bytes.TrimPrefix(text, []byte("\ufeff"))
	if !utf8.Valid(text) { // older files have one byte for each letter
		letters := make([]rune, len(text))
		for i, letter := range text {
			letters[i] = rune(letter)
		}
		text = []byte(string(letters))
	}
	levels := []*component{newComponent()}
	last := "" // the name before, which owns a deeper level
	for line := range strings.Lines(string(text)) {
		line = strings.TrimRight(line, "\r\n\t ")
		name := strings.TrimLeft(line, " ")
		if name == "" {
			continue
		}
		depth := (len(line) - len(name)) / 2
		name, value, _ := strings.Cut(name, "=")
		name = strings.TrimSpace(name)
		if depth >= len(levels) {
			deeper := newComponent()
			levels[len(levels)-1].inside[last] = deeper
			levels = append(levels, deeper)
		}
		levels = levels[:min(depth+1, len(levels))]
		levels[len(levels)-1].values[name] = strings.TrimSpace(value)
		last = name
	}
	return levels[0], nil
}

// componentReader takes values from a level. The first mistakes stay in errs.
type componentReader struct {
	*component
	errs *[]error
}

func openComponent(from io.Reader, file, kind string) (componentReader, error) {
	all, err := readComponent(from)
	if err != nil {
		return componentReader{}, fmt.Errorf("%s file: %w", file, err)
	}
	object := all.inside["PVObject_"]
	if object == nil || all.values["PVObject_"] != kind {
		return componentReader{}, fmt.Errorf("%s file: it does not start with PVObject_=%s", file, kind)
	}
	return componentReader{object, new([]error)}, nil
}

// in is a deeper level. It is empty when the file has none.
func (r componentReader) in(names ...string) componentReader {
	level := r.component
	for _, name := range names {
		if level = level.inside[name]; level == nil {
			level = newComponent()
		}
	}
	return componentReader{level, r.errs}
}

func (r componentReader) fail(err error) { *r.errs = append(*r.errs, err) }

func (r componentReader) has(name string) bool { return r.values[name] != "" }

// number is a value that the file must have.
func (r componentReader) number(name string) float64 {
	if !r.has(name) {
		r.fail(fmt.Errorf("no %s", name))
		return math.NaN()
	}
	return r.optional(name, 0)
}

// optional is a value, or another one when the file has none.
func (r componentReader) optional(name string, other float64) float64 {
	if !r.has(name) {
		return other
	}
	value, err := strconv.ParseFloat(r.values[name], 64)
	if err != nil {
		r.fail(fmt.Errorf("%s is %q and not a number", name, r.values[name]))
	}
	return value
}

// numbers are values with commas between them.
func (r componentReader) numbers(name string) []float64 {
	var values []float64
	for text := range strings.SplitSeq(strings.TrimSuffix(r.values[name], ","), ",") {
		value, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
		if err != nil {
			r.fail(fmt.Errorf("%s is %q and not a list of numbers", name, r.values[name]))
			return nil
		}
		values = append(values, value)
	}
	return values
}

// points are the used points of a profile, two numbers for each.
func (r componentReader) points() [][2]float64 {
	var points [][2]float64
	for i := range int(r.number("NPtsEff")) {
		point := r.numbers(fmt.Sprintf("Point_%d", i+1))
		if len(point) != 2 {
			r.fail(fmt.Errorf("point %d of a profile has %d numbers", i+1, len(point)))
			return nil
		}
		points = append(points, [2]float64(point))
	}
	return points
}

func (r componentReader) name() string {
	about := r.in("PVObject_Commercial").values
	return strings.TrimSpace(about["Manufacturer"] + " " + about["Model"])
}

// gaps are the energies of the help of PVsyst, in eV. Amorphous silicon has losses that
// [PVsystModule] does not know.
var gaps = []struct {
	technology string
	gap        float64
}{{"mtSi", 1.12}, {"mtHIT", 1.12}, {"mtCIS", 1.03}, {"mtCdTe", 1.5}}

// ReadPAN reads a module from a PAN file of PVsyst.
//
// The file has no values for the light and the saturation current. They follow from the
// short circuit and the open circuit, as in PVsyst. The power has to come out within 2% of
// the data sheet, or the file is refused. So are amorphous modules and others with the
// loss by recombination.
func ReadPAN(from io.Reader) (ModuleFile, error) {
	r, err := openComponent(from, "PAN", "pvModule")
	if err != nil {
		return ModuleFile{}, err
	}
	f := ModuleFile{Name: r.name(), Technology: r.values["Technol"], Width: r.in("PVObject_Commercial").optional("Width", 0),
		Height: r.in("PVObject_Commercial").optional("Height", 0), Groups: int(r.optional("NDiode", 0)), MaxVoltage: r.optional("VMaxIEC", 0),
		Bifacial: r.optional("BifacialityFactor", 0), PowerChange: r.optional("muPmpReq", 0) / 100}
	short, open := r.number("Isc"), r.number("Voc")
	change := r.number("muISC") / 1000 // the file has mA and mV
	f.Datasheet = Datasheet{MaxPower: Point{Voltage: r.number("Vmp"), Current: r.number("Imp")}, OpenCircuit: open, ShortCircuit: short,
		CurrentChange: change / short, VoltageChange: r.optional("muVocSpec", math.NaN()) / 1000 / open}
	shunt := r.number("RShunt")
	f.Module = PVsystModule{Series: r.number("RSerie"), Shunt: shunt, ShuntDark: r.optional("Rp_0", 4*shunt), ShuntExponent: r.optional("Rp_Exp", 5.5),
		Ideality: r.number("Gamma"), IdealityChange: r.optional("muGamma", 0), Cells: int(r.number("NCelS")), LightChange: change}
	for _, known := range gaps {
		if strings.HasPrefix(f.Technology, known.technology) {
			f.Module.Gap = known.gap
		}
	}
	if f.Module.Gap == 0 {
		r.fail(fmt.Errorf("there is no model for the technology %q", f.Technology))
	}
	if r.optional("D2MuTau", 0) != 0 {
		r.fail(errors.New("there is no model for the loss by recombination (D2MuTau)"))
	}
	if r.number("GRef") != 1000 || r.number("TRef") != 25 {
		r.fail(errors.New("the values are not for 1000 W/m² and 25 °C"))
	}
	f.Cover = r.cover()
	if err := errors.Join(*r.errs...); err != nil {
		return ModuleFile{}, fmt.Errorf("PAN file: %w", err)
	}

	f.Module = f.Module.through(short, open)
	err = f.Module.Validate()
	if cover, checks := f.Cover.(MeasuredCover); checks {
		err = errors.Join(err, cover.Validate())
	}
	if err == nil {
		power, stated := f.Module.At(1000, 25).MaxPower().Power(), f.Datasheet.MaxPower.Power()
		if !(math.Abs(power/stated-1) < 0.02) {
			err = fmt.Errorf("the values give %.1f W and the data sheet %.1f W", power, stated)
		}
	}
	if err != nil {
		return ModuleFile{}, fmt.Errorf("PAN file: %w", err)
	}
	return f, nil
}

// through sets the light and the saturation current, so that the curve has this short
// circuit current and open circuit voltage.
func (m PVsystModule) through(short, open float64) PVsystModule {
	thermal := m.Ideality * boltzmann * float64(m.Cells) * roomKelvin
	// Light - saturation × grown - voltage / shunt is the current at both points.
	inside := short * m.Series
	atShort, atOpen := math.Expm1(inside/thermal), math.Expm1(open/thermal)
	m.Saturation = (short - (open-inside)/m.Shunt) / (atOpen - atShort)
	m.Light = m.Saturation*atOpen + open/m.Shunt
	return m
}

// WithPowerChange is the module with another change of the ideality, so that its power
// changes by this share for each °C, from 25 to 50 °C at 1000 W/m². The data sheet has the
// value, for example -0.0034, and a [ModuleFile] too.
func (m PVsystModule) WithPowerChange(change float64) (PVsystModule, error) {
	if err := m.Validate(); err != nil {
		return PVsystModule{}, err
	}
	cool, warm := m.At(1000, 25).MaxPower().Power(), 25.0
	miss := func(ideality float64) float64 {
		other := m
		other.IdealityChange = ideality
		return (other.At(1000, 25+warm).MaxPower().Power()/cool-1)/warm - change
	}
	const most = 0.003
	low, high := miss(-most), miss(most)
	if !(low < 0 && high > 0) {
		return PVsystModule{}, fmt.Errorf("no such module changes its power by %g for each °C", change)
	}
	m.IdealityChange = root(-most, most, low, high, 1e-12, miss)
	return m, nil
}

// cover is the profile of the file, or the glass.
func (r componentReader) cover() Cover {
	if r.in("PVObject_IAM").values["IAMMode"] == "UserProfile" {
		var cover MeasuredCover
		for _, point := range r.in("PVObject_IAM", "IAMProfile").points() {
			cover = append(cover, CoverPoint{Angle: point[0], Transmits: point[1]})
		}
		return cover
	}
	switch glass := r.values["FrontSurface"]; glass {
	case "fsARCoating":
		coated := PlainGlass()
		coated.Coating = 1.29
		return coated
	case "": // PVsyst takes this model when a file names no glass
		return ASHRAECover(0.05)
	default:
		return PlainGlass()
	}
}

// ReadOND reads an inverter from an OND file of PVsyst.
//
// It has one curve of the efficiency, or three for three voltages. The limit of the power
// falls with the temperature of the air when the file says so. Above the last temperature
// the limit stays, although a real inverter may switch off there. A limit in kVA counts as
// kW. The power that other devices use (Aux_Loss) is not included.
func ReadOND(from io.Reader) (InverterFile, error) {
	r, err := openComponent(from, "OND", "pvGInverter")
	if err != nil {
		return InverterFile{}, err
	}
	c := r.in("Converter")
	nominal := c.number("PNomConv") * 1000 // the file has kW here and W in the curves
	f := InverterFile{Name: r.name(), ACVoltage: c.optional("VOutConv", 0), Trackers: int(r.optional("NbMPPT", 1)), MaxVoltage: c.number("VAbsMax"),
		TrackLow: c.number("VMppMin"), TrackHigh: c.number("VMPPMax"), MaxCurrent: c.optional("IMaxDC", 0)}
	f.Inverter = CurveInverter{Start: c.number("PSeuil"), Night: r.optional("Night_Loss", 0)}

	voltages, names := []float64{0}, []string{"ProfilPIO"}
	if c.inside["ProfilPIOV1"] != nil {
		voltages, names = c.numbers("VNomEff"), []string{"ProfilPIOV1", "ProfilPIOV2", "ProfilPIOV3"}
	}
	if len(voltages) != len(names) {
		c.fail(fmt.Errorf("VNomEff has %d voltages and not 3", len(voltages)))
		voltages = nil
	}
	for i, voltage := range voltages {
		curve := InverterCurve{Voltage: voltage}
		for _, point := range c.in(names[i]).points() {
			if len(curve.Points) == 0 && point[1] > 0 {
				curve.Points = append(curve.Points, InverterPoint{DC: f.Inverter.Start})
			}
			curve.Points = append(curve.Points, InverterPoint{DC: point[0], AC: point[1]})
		}
		f.Inverter.Curves = append(f.Inverter.Curves, curve)
	}

	// Each power is there up to its temperature. The highest one can be missing.
	for _, level := range [...]struct{ power, air string }{{"PMaxOUT", "TPMax"}, {"PNomConv", "TPNom"}, {"PLim1", "TPLim1"}, {"PLimAbs", "TPLimAbs"}} {
		power := c.optional(level.power, 0) * 1000
		if limits := f.Inverter.Limits; power > 0 && c.has(level.air) {
			limit := PowerLimit{Air: c.number(level.air), AC: power}
			if n := len(limits); n > 0 && !(limit.Air > limits[n-1].Air) {
				continue // a level that is not used
			}
			f.Inverter.Limits = append(limits, limit)
		}
	}
	if len(f.Inverter.Limits) == 0 {
		f.Inverter.Limits = []PowerLimit{{AC: math.Max(nominal, c.optional("PMaxOUT", 0)*1000)}}
	}
	err = errors.Join(*r.errs...)
	if err == nil {
		err = errors.Join(f.Inverter.Validate(), above("number of trackers", float64(f.Trackers)), f.Input(1).Validate())
	}
	if err == nil {
		points := f.Inverter.Curves[0].Points
		if most := points[len(points)-1].AC; !(most > nominal/2 && most < nominal*3) {
			err = fmt.Errorf("the curve ends at %g W and the inverter has %g W", most, nominal)
		}
	}
	if err != nil {
		return InverterFile{}, fmt.Errorf("OND file: %w", err)
	}
	return f, nil
}
