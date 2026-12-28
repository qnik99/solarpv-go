package solarpv

import (
	"math"
	"math/cmplx"
	"time"
)

// DeltaT is the assumed difference between terrestrial time and universal time
// in seconds. It suits the present decades. An error of 10 seconds moves the
// sun by about 0.0001 degrees.
const DeltaT = 67.0

// horizonRefraction is the bending of the light at sunrise and sunset, in degrees.
const horizonRefraction = 0.5667

// SolarConstant is the irradiance at the mean distance of the sun, in W/m².
const SolarConstant = 1366.1

// Place is a point on the earth. North and east are positive.
type Place struct {
	Latitude, Longitude float64 // degrees
	Altitude            float64 // m
}

// Air bends the light near the horizon. With a pressure of 0 it does not.
type Air struct {
	Pressure    float64 // Pa
	Temperature float64 // °C
}

// AirAt is the air at an altitude, with the pressure of the standard atmosphere.
func AirAt(altitude, temperature float64) Air {
	return Air{Pressure: PressureAt(altitude), Temperature: temperature}
}

// SunPosition is where the sun stands, seen from a place. The apparent angles
// include the bending of the light by the air.
type SunPosition struct {
	Zenith, ApparentZenith       float64 // degrees from straight up
	Elevation, ApparentElevation float64 // degrees above the horizon
	Azimuth                      float64 // degrees clockwise from north
	EquationOfTime               float64 // minutes
}

// SunAt is the position of the sun by the solar position algorithm of NREL. The
// moment counts exactly: for a value that is the mean of an hour, use the middle
// of that hour.
func SunAt(t time.Time, place Place, air Air) SunPosition {
	return SunAtDeltaT(t, place, air, DeltaT)
}

// SunAtDeltaT is [SunAt] with another difference between terrestrial and
// universal time, for dates far from the present.
func SunAtDeltaT(t time.Time, place Place, air Air, deltaT float64) SunPosition {
	day := julianDay(t)
	century := (day - 2451545) / 36525
	ephemerisCentury := (day + deltaT/86400 - 2451545) / 36525
	millennium := ephemerisCentury / 10

	distance := sunDistance(millennium)
	geocentricLongitude := turn(series(millennium, longitude0, longitude1, longitude2, longitude3, longitude4, longitude5)/radian + 180)
	geocentricLatitude := -series(millennium, latitude0, latitude1) / radian

	nutationLongitude, nutationObliquity := nutation(ephemerisCentury)
	obliquity := meanObliquity(millennium)/3600 + nutationObliquity
	longitude := geocentricLongitude + nutationLongitude - 20.4898/(3600*distance)

	siderealTime := turn(280.46061837+360.98564736629*(day-2451545)+
		0.000387933*century*century-century*century*century/38710000) +
		nutationLongitude*cosd(obliquity)

	rightAscension := turn(math.Atan2(sind(longitude)*cosd(obliquity)-
		math.Tan(geocentricLatitude*radian)*sind(obliquity), cosd(longitude)) / radian)
	declination := math.Asin(sind(geocentricLatitude)*cosd(obliquity)+
		cosd(geocentricLatitude)*sind(obliquity)*sind(longitude)) / radian
	hourAngle := turn(siderealTime + place.Longitude - rightAscension)

	// From the centre of the earth to the place on its surface.
	parallax := 8.794 / (3600 * distance)
	reduced := math.Atan(0.99664719 * math.Tan(place.Latitude*radian))
	x := math.Cos(reduced) + place.Altitude/6378140*cosd(place.Latitude)
	y := 0.99664719*math.Sin(reduced) + place.Altitude/6378140*sind(place.Latitude)
	denominator := cosd(declination) - x*sind(parallax)*cosd(hourAngle)
	shift := math.Atan2(-x*sind(parallax)*sind(hourAngle), denominator) / radian
	localDeclination := math.Atan2((sind(declination)-y*sind(parallax))*cosd(shift), denominator) / radian
	localHourAngle := hourAngle - shift

	elevation := math.Asin(sind(place.Latitude)*sind(localDeclination)+
		cosd(place.Latitude)*cosd(localDeclination)*cosd(localHourAngle)) / radian
	apparent := elevation + refraction(elevation, air)
	azimuth := math.Atan2(sind(localHourAngle), cosd(localHourAngle)*sind(place.Latitude)-
		math.Tan(localDeclination*radian)*cosd(place.Latitude)) / radian

	return SunPosition{
		Zenith: 90 - elevation, ApparentZenith: 90 - apparent,
		Elevation: elevation, ApparentElevation: apparent,
		Azimuth:        turn(turn(azimuth) + 180),
		EquationOfTime: equationOfTime(millennium, rightAscension, nutationLongitude*cosd(obliquity)),
	}
}

// EarthSunDistance is the distance to the sun in astronomical units.
func EarthSunDistance(t time.Time) float64 {
	return sunDistance((julianDay(t) + DeltaT/86400 - 2451545) / 365250)
}

// Extraterrestrial is the irradiance above the atmosphere by the series of
// Spencer, for the day of the year in universal time.
func Extraterrestrial(t time.Time) float64 {
	angle := 2 * math.Pi / 365 * float64(t.UTC().YearDay()-1)
	return SolarConstant * (1.00011 + 0.034221*math.Cos(angle) + 0.00128*math.Sin(angle) +
		0.000719*math.Cos(2*angle) + 7.7e-05*math.Sin(2*angle))
}

func julianDay(t time.Time) float64 {
	return (float64(t.Unix())+float64(t.Nanosecond())/1e9)/86400 + 2440587.5
}

func sunDistance(millennium float64) float64 {
	return series(millennium, radius0, radius1, radius2, radius3, radius4)
}

// series adds the periodic terms of each table, times the power of its place.
func series(x float64, tables ...[][3]float64) float64 {
	sum, power := 0.0, 1.0
	for _, table := range tables {
		part := 0.0
		for _, term := range table {
			part += term[0] * cosTurns((term[1]+term[2]*x)*(1/(2*math.Pi)))
		}
		sum += part * power
		power *= x
	}
	return sum / 1e8
}

// cosTurns is the cosine of an angle in turns of 360 degrees. The sun needs so many
// that this is several times faster than [math.Cos], with an error below 1e-15.
func cosTurns(angle float64) float64 {
	const (
		x   = 2 * math.Pi
		x3  = x * x * x / 6
		x5  = x3 * x * x / (4 * 5)
		x7  = x5 * x * x / (6 * 7)
		x9  = x7 * x * x / (8 * 9)
		x11 = x9 * x * x / (10 * 11)
		x13 = x11 * x * x / (12 * 13)
		x15 = x13 * x * x / (14 * 15)
		x17 = x15 * x * x / (16 * 17)
		x19 = x17 * x * x / (18 * 19)
	)
	// The cosine is the sine of what is missing to a quarter turn, by its series.
	q := 0.25 - math.Abs(angle-math.Floor(angle+0.5))
	q2 := q * q
	return q * (x - q2*(x3-q2*(x5-q2*(x7-q2*(x9-q2*(x11-q2*(x13-q2*(x15-q2*(x17-q2*x19)))))))))
}

// nutation is the small swing of the axis of the earth, in degrees.
func nutation(t float64) (longitude, obliquity float64) {
	t2, t3 := t*t, t*t*t
	angles := [5]float64{
		297.85036 + 445267.111480*t - 0.0019142*t2 + t3/189474, // elongation of the moon
		357.52772 + 35999.050340*t - 0.0001603*t2 - t3/300000,  // anomaly of the sun
		134.96298 + 477198.867398*t + 0.0086972*t2 + t3/56250,  // anomaly of the moon
		93.27191 + 483202.017538*t - 0.0036825*t2 + t3/327270,  // latitude of the moon
		125.04452 - 1934.136261*t + 0.0020708*t2 + t3/450000,   // ascending node of the moon
	}
	// Every term is the sine and cosine of a sum of whole multiples of the angles.
	// As points on a circle, the multiples are powers and the sum is a product.
	const most = 3
	var circle [5][2*most + 1]complex128 // from -most to most times each angle
	for i, angle := range angles {
		sin, cos := math.Sincos(angle * radian)
		circle[i][most] = 1
		for k := 1; k <= most; k++ {
			circle[i][most+k] = circle[i][most+k-1] * complex(cos, sin)
			circle[i][most-k] = cmplx.Conj(circle[i][most+k])
		}
	}
	for row, multiples := range nutationArguments {
		point := complex(1, 0)
		for i, multiple := range multiples {
			if multiple != 0 {
				point *= circle[i][most+int(multiple)]
			}
		}
		terms := nutationTerms[row]
		longitude += (terms[0] + terms[1]*t) * imag(point)
		obliquity += (terms[2] + terms[3]*t) * real(point)
	}
	return longitude / 36000000, obliquity / 36000000
}

// meanObliquity is the tilt of the axis of the earth, in seconds of arc.
func meanObliquity(millennium float64) float64 {
	u, sum := millennium/10, 0.0
	terms := [...]float64{84381.448, -4680.93, -1.55, 1999.25, -51.38, -249.67, -39.05, 7.12, 27.87, 5.79, 2.45}
	for i := len(terms) - 1; i >= 0; i-- {
		sum = sum*u + terms[i]
	}
	return sum
}

// refraction is how far the air lifts the sun. Below the horizon it is 0.
func refraction(elevation float64, air Air) float64 {
	if elevation < -(0.26667 + horizonRefraction) {
		return 0
	}
	return air.Pressure / 100 / 1010 * (283 / (273 + air.Temperature)) *
		1.02 / (60 * math.Tan((elevation+10.3/(elevation+5.11))*radian))
}

func equationOfTime(millennium, rightAscension, nutation float64) float64 {
	m := millennium
	mean := 280.4664567 + 360007.6982779*m + 0.03032028*m*m + m*m*m/49931 - m*m*m*m/15300 - m*m*m*m*m/2000000
	minutes := 4 * turn(mean-0.0057183-rightAscension+nutation)
	if minutes > 20 {
		minutes -= 1440
	}
	return minutes
}
