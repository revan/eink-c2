package font

import (
	"bytes"
	_ "embed"
	"sync"
)

// Scientifica 2.3 by Akshay Oppiliappan, SIL Open Font License 1.1; see
// scientifica/LICENSE.
var (
	//go:embed scientifica/scientifica-11.bdf
	regularBDF []byte
	//go:embed scientifica/scientificaBold-11.bdf
	boldBDF []byte
)

// Regular and Bold return the embedded Scientifica fonts, parsed on first
// use. Their native size is 11 pixels (ascent 9, descent 2) with a 5-pixel
// cell.
var (
	Regular = sync.OnceValue(func() *Font { return mustParse(regularBDF) })
	Bold    = sync.OnceValue(func() *Font { return mustParse(boldBDF) })
)

func mustParse(b []byte) *Font {
	f, err := Parse(bytes.NewReader(b))
	if err != nil {
		panic("embedded font: " + err.Error())
	}
	return f
}
