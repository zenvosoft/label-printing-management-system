package gs1

import (
	"strings"
	"testing"
)

func TestCheckDigits(t *testing.T) {
	// Worked examples of the GS1 documentation for GTIN-13 and SSCC.
	if got := CheckDigit("629104150021"); got != '3' {
		t.Errorf("GTIN-13 check digit %c", got)
	}
	if got, err := SSCC("3", "7610425", 2123456); err != nil || got != "376104250021234569" {
		t.Error(got, err)
	}
	if _, err := GTIN14("6291041500214"); err == nil {
		t.Error("wrong check digit accepted")
	}
	if _, err := SSCC("0", "123456789012", 10000); err == nil {
		t.Error("overflow accepted")
	}
}

func TestPatterns(t *testing.T) {
	seen := map[string]bool{}
	if len(patterns) != 107 {
		t.Fatal(len(patterns))
	}
	for v, p := range patterns {
		sum := 0
		for _, w := range p {
			sum += int(w - '0')
		}
		if v < 106 && sum != 11 || v == 106 && sum != 13 || seen[p] {
			t.Errorf("pattern %d %s", v, p)
		}
		seen[p] = true
	}
}

func TestDataAndParse(t *testing.T) {
	in := []Element{{"01", "06291041500213"}, {"10", "L-7/a"}, {"17", "270131"}, {"21", "A12345"}}
	data, err := Data(in)
	if err != nil || data != "010629104150021310L-7/a\x1d1727013121A12345" {
		t.Fatalf("%q %v", data, err)
	}
	for _, scan := range []string{data, "]C1" + data, Readable(in) + "\r\n"} {
		out, err := Parse(scan)
		if err != nil || Readable(out) != Readable(in) {
			t.Error(out, err)
		}
	}
	// The length of (402) is fixed but not predefined, so it needs a separator;
	// (3302) does not.
	data, err = Data([]Element{{"402", "76104250000000009"}, {"3302", "050000"}, {"10", "A"}})
	if err != nil || strings.Count(data, Separator) != 1 {
		t.Errorf("%q %v", data, err)
	}
	for _, bad := range []string{"", "99123", "0106291041500214", "0112", "17271331", "(01)123", "10"} {
		if out, err := Parse(bad); err == nil {
			t.Errorf("%q accepted as %v", bad, out)
		}
	}
}

func total(widths []int) int {
	n := 0
	for _, w := range widths {
		n += w
	}
	return n
}

func TestSymbols(t *testing.T) {
	for data, want := range map[string]string{
		"00376104250021234569":        ">;>800376104250021234569",
		"10AB>1":                      ">:>810AB>01",
		"0106291041500213103\x1d3712": ">;>8010629104150021310>63>8>53712",
	} {
		if got := ZPL(data, true); got != want {
			t.Errorf("%q: %s, want %s", data, got, want)
		}
	}
	if got := ZPL("A^1~", false); got != ">:A><1>=" {
		t.Error(got)
	}
	// SSCC: start, FNC1, 10 pairs and check are 13 symbols of 11 modules, and
	// a stop of 13.
	if n := total(Bars("00376104250021234569", true)); n != 13*11+13 {
		t.Error(n)
	}
	widths, err := EAN13("6291041500213")
	if err != nil || total(widths) != 95 || len(widths) != 59 {
		t.Error(err, total(widths), len(widths))
	}
	if _, err := EAN13("6291041500214"); err == nil {
		t.Error("wrong check digit accepted")
	}
}
