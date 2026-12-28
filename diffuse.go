package solarpv

import "math"

// DiffuseCover is a [Cover] that also takes away the share of the diffuse light that
// the glass reflects. Without it, as in PVWatts, all diffuse light gets through.
type DiffuseCover struct {
	Cover
	table [diffuseSteps + 1][2]float64 // for the sky and the ground, by the tilt
}

const (
	diffuseSteps = 36 // each of 5 degrees
	diffuseRings = 180
)

// WithDiffuse makes a [DiffuseCover]. It adds up the light from all directions, which
// takes a tenth of a second or so. So make it once and use it for all arrays.
func WithDiffuse(cover Cover) DiffuseCover {
	d := DiffuseCover{Cover: cover}
	for i := range d.table {
		tilt := float64(i) * 180 / diffuseSteps
		d.table[i] = [2]float64{diffuseThrough(cover, tilt, false), diffuseThrough(cover, tilt, true)}
	}
	return d
}

// TransmitsDiffuse is the share of the light of the sky and of the ground that gets
// through, for a tilt of the panel in degrees.
func (d DiffuseCover) TransmitsDiffuse(tilt float64) (sky, ground float64) {
	place := math.Min(math.Max(tilt, 0), 180) * diffuseSteps / 180
	i := min(int(place), diffuseSteps-1)
	part := place - float64(i)
	return d.table[i][0]*(1-part) + d.table[i+1][0]*part, d.table[i][1]*(1-part) + d.table[i+1][1]*part
}

// Validate checks the cover inside, when that can be checked.
func (d DiffuseCover) Validate() error {
	if cover, checks := d.Cover.(interface{ Validate() error }); checks {
		return cover.Validate()
	}
	return nil
}

// diffuseThrough adds up the light from small pieces of the even sky, or of the even
// ground, by Marion (2017).
func diffuseThrough(cover Cover, tilt float64, ground bool) float64 {
	const step = math.Pi / diffuseRings
	through, all := 0.0, 0.0
	for ring := range diffuseRings / 2 {
		from := float64(ring) * step
		if ground {
			from += math.Pi / 2
		}
		area := math.Cos(from) - math.Cos(from+step)
		upright, flat := cosd(tilt)*math.Cos(from+step/2), sind(tilt)*math.Sin(from+step/2)
		for around := range diffuseRings { // the other half looks the same
			facing := upright + flat*math.Cos((float64(around)+0.5)*step)
			if angle := math.Acos(math.Min(math.Max(facing, -1), 1)); angle < math.Pi/2 {
				all += facing * area
				through += facing * area * cover.Transmits(angle/radian)
			}
		}
	}
	if all == 0 {
		return 0
	}
	return through / all
}
