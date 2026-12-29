package mtaarrivals

import (
	_ "embed"
	"image/color"
	"strings"
)

// line is a subway line as configured.
type line struct {
	// feed is the realtime feed carrying it, as the last part of the feed
	// URL (nyct/<feed>).
	feed string
	// routes are the GTFS route IDs counted as this line: the line itself
	// and its express variant, if any.
	routes []string
	// badge is the text in the line's bullet.
	badge string
	// color is the bullet's color, from the MTA's brand colors.
	color color.RGBA
}

// The MTA's subway brand colors ("MTA Brand Colors / Subway, SIR & ADA",
// mta.info/document/168976), as hex/RGB.
var (
	red        = color.RGBA{0xD8, 0x22, 0x33, 0xFF}
	darkGreen  = color.RGBA{0x00, 0x99, 0x52, 0xFF}
	purple     = color.RGBA{0x9A, 0x38, 0xA1, 0xFF}
	blue       = color.RGBA{0x00, 0x62, 0xCF, 0xFF}
	orange     = color.RGBA{0xEB, 0x68, 0x00, 0xFF}
	lightGreen = color.RGBA{0x79, 0x95, 0x34, 0xFF}
	brown      = color.RGBA{0x8E, 0x5C, 0x33, 0xFF}
	grey       = color.RGBA{0x7C, 0x85, 0x8C, 0xFF}
	yellow     = color.RGBA{0xF6, 0xBC, 0x26, 0xFF}
	mtaBlue    = color.RGBA{0x08, 0x17, 0x9C, 0xFF}
)

// lines are the configurable lines, by GTFS route ID. The three shuttles
// all show as "S" to riders but are separate routes, so they are
// configured by route ID.
var lines = map[string]line{
	"1":  {"gtfs", []string{"1"}, "1", red},
	"2":  {"gtfs", []string{"2"}, "2", red},
	"3":  {"gtfs", []string{"3"}, "3", red},
	"4":  {"gtfs", []string{"4"}, "4", darkGreen},
	"5":  {"gtfs", []string{"5"}, "5", darkGreen},
	"6":  {"gtfs", []string{"6", "6X"}, "6", darkGreen},
	"7":  {"gtfs", []string{"7", "7X"}, "7", purple},
	"GS": {"gtfs", []string{"GS"}, "S", grey},
	"A":  {"gtfs-ace", []string{"A"}, "A", blue},
	"C":  {"gtfs-ace", []string{"C"}, "C", blue},
	"E":  {"gtfs-ace", []string{"E"}, "E", blue},
	"H":  {"gtfs-ace", []string{"H"}, "S", grey},
	"B":  {"gtfs-bdfm", []string{"B"}, "B", orange},
	"D":  {"gtfs-bdfm", []string{"D"}, "D", orange},
	"F":  {"gtfs-bdfm", []string{"F", "FX"}, "F", orange},
	"M":  {"gtfs-bdfm", []string{"M"}, "M", orange},
	"FS": {"gtfs-bdfm", []string{"FS"}, "S", grey},
	"G":  {"gtfs-g", []string{"G"}, "G", lightGreen},
	"J":  {"gtfs-jz", []string{"J"}, "J", brown},
	"Z":  {"gtfs-jz", []string{"Z"}, "Z", brown},
	"L":  {"gtfs-l", []string{"L"}, "L", grey},
	"N":  {"gtfs-nqrw", []string{"N"}, "N", yellow},
	"Q":  {"gtfs-nqrw", []string{"Q"}, "Q", yellow},
	"R":  {"gtfs-nqrw", []string{"R"}, "R", yellow},
	"W":  {"gtfs-nqrw", []string{"W"}, "W", yellow},
	"SI": {"gtfs-si", []string{"SI"}, "SIR", mtaBlue},
}

//go:generate go run ./genstops -o stops.tsv
//go:embed stops.tsv
var stopsTSV string

// stations maps parent station IDs (no N/S suffix) to names, from the
// static GTFS.
var stations = func() map[string]string {
	m := map[string]string{}
	for l := range strings.SplitSeq(stopsTSV, "\n") {
		id, name, ok := strings.Cut(l, "\t")
		if ok && !strings.HasPrefix(l, "#") {
			m[id] = name
		}
	}
	return m
}()

// stationOf returns a platform's parent station ID.
func stationOf(stopID string) string {
	if s, ok := strings.CutSuffix(stopID, "N"); ok {
		return s
	}
	s, _ := strings.CutSuffix(stopID, "S")
	return s
}
