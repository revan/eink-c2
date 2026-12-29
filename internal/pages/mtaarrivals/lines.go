package mtaarrivals

import (
	_ "embed"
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
}

// lines are the configurable lines, by GTFS route ID. The three shuttles
// all show as "S" to riders but are separate routes, so they are
// configured by route ID.
var lines = map[string]line{
	"1":  {"gtfs", []string{"1"}, "1"},
	"2":  {"gtfs", []string{"2"}, "2"},
	"3":  {"gtfs", []string{"3"}, "3"},
	"4":  {"gtfs", []string{"4"}, "4"},
	"5":  {"gtfs", []string{"5"}, "5"},
	"6":  {"gtfs", []string{"6", "6X"}, "6"},
	"7":  {"gtfs", []string{"7", "7X"}, "7"},
	"GS": {"gtfs", []string{"GS"}, "S"},
	"A":  {"gtfs-ace", []string{"A"}, "A"},
	"C":  {"gtfs-ace", []string{"C"}, "C"},
	"E":  {"gtfs-ace", []string{"E"}, "E"},
	"H":  {"gtfs-ace", []string{"H"}, "S"},
	"B":  {"gtfs-bdfm", []string{"B"}, "B"},
	"D":  {"gtfs-bdfm", []string{"D"}, "D"},
	"F":  {"gtfs-bdfm", []string{"F", "FX"}, "F"},
	"M":  {"gtfs-bdfm", []string{"M"}, "M"},
	"FS": {"gtfs-bdfm", []string{"FS"}, "S"},
	"G":  {"gtfs-g", []string{"G"}, "G"},
	"J":  {"gtfs-jz", []string{"J"}, "J"},
	"Z":  {"gtfs-jz", []string{"Z"}, "Z"},
	"L":  {"gtfs-l", []string{"L"}, "L"},
	"N":  {"gtfs-nqrw", []string{"N"}, "N"},
	"Q":  {"gtfs-nqrw", []string{"Q"}, "Q"},
	"R":  {"gtfs-nqrw", []string{"R"}, "R"},
	"W":  {"gtfs-nqrw", []string{"W"}, "W"},
	"SI": {"gtfs-si", []string{"SI"}, "SIR"},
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
