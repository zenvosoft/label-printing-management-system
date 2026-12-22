package label

import (
	"strings"
	"testing"
)

func TestDraw(t *testing.T) {
	d, err := Draw(100, 50, 203, []Element{
		{No: 1, Kind: Text, X: 5, Y: 3, W: 40, Size: 4, Lines: 2, Content: "Salt^~_ & Käse"},
		{No: 2, Kind: GS1128, X: 5, Y: 15, H: 15, Module: 0.25, Size: 3, Readable: true, Content: "(01)06291041500213(10)L1"},
		{No: 3, Kind: Box, X: 1, Y: 1, W: 98, H: 48, Thick: 0.5},
	}, Limits{Module: 0.25, Bar: 12})
	if err != nil {
		t.Fatal(err)
	}
	if d.Width != 799 || d.Height != 400 || len(d.Warnings) != 0 {
		t.Error(d.Width, d.Height, d.Warnings)
	}
	z := d.ZPL(5)
	for _, want := range []string{"^PW799", "^FDSalt_5E_7E_5F & K_C3_A4se^FS", "^BCN,120,N,N,N,N^FD>;>8010629104150021310>6L1^FS", "^PQ5", "^GB783,384,4"} {
		if !strings.Contains(z, want) {
			t.Errorf("%s is missing in\n%s", want, z)
		}
	}
	if d.Codes[0] != "(01)06291041500213(10)L1" {
		t.Error(d.Codes)
	}
}

func TestWarnings(t *testing.T) {
	d, err := Draw(50, 30, 203, []Element{
		{No: 1, Kind: Text, X: 1, Y: 1, W: 20, Size: 5, Lines: 1, Content: "A name that is far too long"},
		{No: 2, Kind: EAN13, X: 0, Y: 10, H: 5, Module: 0.125, Content: "6291041500213"},
		{No: 3, Kind: Box, X: 45, Y: 1, W: 10, H: 1},
	}, Limits{Module: 0.25, Bar: 12})
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(d.Warnings, "\n")
	for _, want := range []string{"needs more room", "narrowest bar is 0.125", "bars are 5.0 mm", "less than 11 modules", "Element 3: it reaches beyond"} {
		if !strings.Contains(all, want) {
			t.Errorf("%q is missing in\n%s", want, all)
		}
	}
	if _, err := Draw(50, 30, 203, []Element{{No: 4, Kind: GS1128, Content: "(17)991399"}}, Limits{}); err == nil {
		t.Error("a wrong date was accepted")
	}
}

func TestWrap(t *testing.T) {
	lines, fits := wrap("one two three four", 1, 5, 3)
	if !fits || strings.Join(lines, "|") != "one two|three four" {
		t.Error(lines, fits)
	}
	if _, fits := wrap("one two three four", 1, 5, 1); fits {
		t.Error("two lines fit into one")
	}
}
