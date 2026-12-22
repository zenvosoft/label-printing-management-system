package domain

import (
	"testing"
	"time"
)

func TestDates(t *testing.T) {
	day := func(s string) time.Time {
		d, err := time.Parse(iso, s)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	for _, c := range []struct {
		base string
		in   Input
		want string
	}{
		{"2026-01-31", Input{Months: 1}, "2026-02-28"},
		{"2027-12-31", Input{Months: 2}, "2028-02-29"},
		{"2026-01-31", Input{Months: 12, Days: -1}, "2027-01-30"},
		{"2026-03-10", Input{Months: 6, EndOfMonth: true}, "2026-09-30"},
		{"2026-12-05", Input{EndOfMonth: true}, "2026-12-31"},
		{"2026-03-31", Input{Months: -1}, "2026-02-28"},
	} {
		if got := c.in.calculate(day(c.base)); got != c.want {
			t.Errorf("%s %+v: %s, want %s", c.base, c.in, got, c.want)
		}
	}
	for format, want := range map[string]string{"DD.MM.YYYY": "05.09.2026", "YYMMDD": "260905", "DD MMM YY": "05 SEP 26"} {
		if got, err := formatDate("2026-09-05", format); err != nil || got != want {
			t.Error(format, got, err)
		}
	}
	if _, err := formatDate("2026-09-05", "15:04"); err == nil {
		t.Error("a format without date was accepted")
	}
}

func TestFill(t *testing.T) {
	d := data{itemCode: "A", item: map[string]string{"net": "340 g"}, fields: map[string]bool{"net": true, "gtin": true},
		inputs: []Input{{Name: "sn", Source: Counter, Prefix: "X", Width: 3}, {Name: "best", Source: Date, Format: "DD.MM.YYYY"}},
		values: map[string]string{"best": "2027-01-31"}, counters: map[string]int64{"sn": 998}, position: 2, first: 1, labels: 9}
	got, err := d.fill("{item.code} {item.net} {item.gtin}{sn} {best} {best:YYMMDD} {label}/{labels} {x")
	if want := "A 340 g X999 31.01.2027 270131 2/9 {x"; err != nil || got != want {
		t.Errorf("%q, want %q, %v", got, want, err)
	}
	d.position = 3
	for _, bad := range []string{"{sn}", "{lot}", "{item.colour}", "{sn:YY}", "{best:HH}"} {
		if got, err := d.fill(bad); err == nil {
			t.Errorf("%s gave %q", bad, got)
		}
	}
}

func TestSameCode(t *testing.T) {
	const want = "(01)06291041500213(10)L1"
	for scan, ok := range map[string]bool{want: true, "]C1010629104150021310L1": true, "010629104150021310L2": false, "": false} {
		if sameCode(want, scan) != ok {
			t.Error(scan)
		}
	}
	if !sameCode("6291041500213", "]E06291041500213") || sameCode("ABC", "ABD") {
		t.Error("plain codes")
	}
}
