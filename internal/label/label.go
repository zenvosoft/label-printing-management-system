// Package label turns a finished layout, measured in millimetres, into shapes
// for the screen and into ZPL II for a printer. Both come from the same dots,
// so what differs on paper is the font only.
package label

import (
	"fmt"
	"math"
	"strings"

	"zenvosoft.com/label-printing-management-system/internal/gs1"
)

// Kinds of element.
const (
	Text    = "text"
	Code128 = "code128"
	GS1128  = "gs1"
	EAN13   = "ean13"
	Box     = "box"
)

// Element is one thing on a label with its final content.
type Element struct {
	No       int
	Kind     string
	X, Y     float64 // upper left corner, mm
	W, H     float64 // width of a text or box, height of bars or box, mm
	Size     float64 // height of the letters, mm
	Lines    int     // most lines of a text
	Align    string  // L, C or R
	Module   float64 // narrowest bar, mm
	Readable bool    // write the content below the bars
	Thick    float64 // line of a box, mm; 0 fills it
	Content  string
}

// Shape is one drawn thing. All measures are printer dots.
type Shape struct {
	Kind       string // rect, frame, bars or text
	X, Y, W, H float64
	Path       string
	Text       string
	Stroke     float64
	Fit        bool // squeeze the text into W, because the estimate says that it is wider
}

// Baseline is where text of this height stands.
func (s Shape) Baseline() float64 { return s.Y + s.H*0.8 }

// Tag marks an element in the drawing of the designer.
type Tag struct {
	No   int
	X, Y float64
}

// Drawing is a label ready for screen and printer.
type Drawing struct {
	Width, Height int // dots
	MMW, MMH      float64
	Shapes        []Shape
	Tags          []Tag
	Warnings      []string
	Codes         []string // readable content of each barcode
	zpl           []string
}

// widths of characters as a share of the letter height, close to the printer
// font 0 and to narrow sans serif fonts.
func charWidth(r rune) float64 {
	switch {
	case strings.ContainsRune("iIlj.,:;|!'`", r):
		return 0.26
	case strings.ContainsRune(" ftr()[]-/\"*", r):
		return 0.34
	case strings.ContainsRune("mwMW@%&", r):
		return 0.78
	case r >= '0' && r <= '9':
		return 0.5
	case r >= 'A' && r <= 'Z', r > 0x2e80:
		return 0.6
	}
	return 0.5
}

// TextWidth estimates how wide a text prints, in units of the letter height.
func TextWidth(s string) float64 {
	w := 0.0
	for _, r := range s {
		w += charWidth(r)
	}
	return w
}

// wrap breaks text at spaces so that every line fits. fits is false when a
// line is still too wide or there are more lines than allowed; nothing is
// cut away, because a missing word on a label is worse than an ugly one.
func wrap(text string, size, width float64, most int) (lines []string, fits bool) {
	fits = true
	for _, part := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := ""
		for _, word := range strings.Fields(part) {
			next := strings.TrimSpace(line + " " + word)
			if line != "" && TextWidth(next)*size > width {
				lines = append(lines, line)
				next = word
			}
			line = next
			if TextWidth(line)*size > width+1e-6 {
				fits = false
			}
		}
		lines = append(lines, line)
	}
	return lines, fits && len(lines) <= max(most, 1)
}

// escape writes text for ^FH: every byte that a printer could read as a
// command, or that is not plain ASCII, becomes _xx.
func escape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 32 || c > 126 || c == '^' || c == '~' || c == '_' {
			fmt.Fprintf(&b, "_%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// Limits are the measures below which a barcode gets a warning.
type Limits struct {
	Module float64 // mm
	Bar    float64 // mm
}

// Draw places every element. An error means that the label cannot be printed
// at all; warnings are for people to judge.
func Draw(widthMM, heightMM float64, dpi int, elements []Element, lim Limits) (Drawing, error) {
	dots := func(mm float64) float64 { return math.Round(mm / 25.4 * float64(dpi)) }
	d := Drawing{Width: int(dots(widthMM)), Height: int(dots(heightMM)), MMW: widthMM, MMH: heightMM}
	warn := func(no int, format string, args ...any) {
		d.Warnings = append(d.Warnings, fmt.Sprintf("Element %d: ", no)+fmt.Sprintf(format, args...))
	}
	inside := func(no int, x, y, w, h float64) {
		if x < 0 || y < 0 || x+w > float64(d.Width) || y+h > float64(d.Height) {
			warn(no, "it reaches beyond the edge of the label.")
		}
	}
	for _, e := range elements {
		x, y := dots(e.X), dots(e.Y)
		d.Tags = append(d.Tags, Tag{e.No, x, y})
		switch e.Kind {
		case Text:
			d.text(e, x, y, dots, inside, warn)
		case Box:
			w, h, t := max(dots(e.W), 1), max(dots(e.H), 1), dots(e.Thick)
			s := Shape{Kind: "rect", X: x, Y: y, W: w, H: h}
			if t > 0 && 2*t < w && 2*t < h {
				s = Shape{Kind: "frame", X: x + t/2, Y: y + t/2, W: w - t, H: h - t, Stroke: t}
			} else {
				t = min(w, h)
			}
			inside(e.No, x, y, w, h)
			d.Shapes = append(d.Shapes, s)
			d.zpl = append(d.zpl, fmt.Sprintf("^FO%.0f,%.0f^GB%.0f,%.0f,%.0f^FS", x, y, w, h, t))
		default:
			if err := d.barcode(e, x, y, dpi, dots, inside, warn, lim); err != nil {
				return Drawing{}, fmt.Errorf("element %d: %w", e.No, err)
			}
		}
	}
	return d, nil
}

func (d *Drawing) text(e Element, x, y float64, dots func(float64) float64, inside func(int, float64, float64, float64, float64), warn func(int, string, ...any)) {
	size, width := max(dots(e.Size), 8), dots(e.W)
	lines, fits := wrap(e.Content, size, width, e.Lines)
	if !fits {
		warn(e.No, "the text needs more room than its box of %g mm and %d lines: %q.", e.W, max(e.Lines, 1), e.Content)
	}
	step := math.Round(size * 1.15)
	inside(e.No, x, y, width, step*float64(len(lines)-1)+size)
	for i, line := range lines {
		if line == "" {
			continue
		}
		w := TextWidth(line) * size
		left := x
		switch e.Align {
		case "C":
			left += math.Max(0, (width-w)/2)
		case "R":
			left += math.Max(0, width-w)
		}
		left = math.Round(left)
		top := y + step*float64(i)
		d.Shapes = append(d.Shapes, Shape{Kind: "text", X: left, Y: top, W: math.Min(w, width), H: size, Text: line, Fit: w > width})
		d.zpl = append(d.zpl, fmt.Sprintf("^FO%.0f,%.0f^A0N,%.0f,%.0f^FH^FD%s^FS", left, top, size, size, escape(line)))
	}
}

func (d *Drawing) barcode(e Element, x, y float64, dpi int, dots func(float64) float64, inside func(int, float64, float64, float64, float64), warn func(int, string, ...any), lim Limits) error {
	var (
		widths   []int
		readable = e.Content
		field    string
		quiet    = 10.0
		err      error
	)
	module, height := max(dots(e.Module), 1), max(dots(e.H), 1)
	switch e.Kind {
	case Code128:
		if !gs1.Plain(e.Content) {
			return fmt.Errorf("a Code 128 barcode needs plain letters, digits and signs, not %q", e.Content)
		}
		widths = gs1.Bars(e.Content, false)
		field = fmt.Sprintf("^BCN,%.0f,N,N,N,N^FD%s", height, gs1.ZPL(e.Content, false))
	case GS1128:
		list, err := gs1.Parse(e.Content)
		if err != nil {
			return err
		}
		data, err := gs1.Data(list)
		if err != nil {
			return err
		}
		readable = gs1.Readable(list)
		widths = gs1.Bars(data, true)
		field = fmt.Sprintf("^BCN,%.0f,N,N,N,N^FD%s", height, gs1.ZPL(data, true))
	case EAN13:
		if widths, err = gs1.EAN13(e.Content); err != nil {
			return err
		}
		if len(readable) == 14 {
			readable = readable[1:]
		} else if len(readable) == 12 {
			readable = "0" + readable
		}
		quiet = 11 // left of the symbol; 7 are enough on the right
		field = fmt.Sprintf("^BEN,%.0f,N,N^FD%s", height, readable[:12])
	default:
		return fmt.Errorf("the kind %q is not known", e.Kind)
	}
	var path strings.Builder
	at := x
	for i, w := range widths {
		n := float64(w) * module
		if i%2 == 0 {
			fmt.Fprintf(&path, "M%.0f %.0fh%.0fv%.0fh-%.0fz", at, y, n, height, n)
		}
		at += n
	}
	total := at - x
	d.Shapes = append(d.Shapes, Shape{Kind: "bars", X: x, Y: y, W: total, H: height, Path: path.String()})
	d.zpl = append(d.zpl, fmt.Sprintf("^BY%.0f^FO%.0f,%.0f%s^FS", module, x, y, field))
	d.Codes = append(d.Codes, readable)
	bottom := height
	if e.Readable {
		size := max(dots(math.Max(e.Size, 2)), 8)
		w := TextWidth(readable) * size
		left := math.Round(x + math.Max(0, (total-w)/2))
		top := y + height + math.Round(size*0.3)
		d.Shapes = append(d.Shapes, Shape{Kind: "text", X: left, Y: top, W: math.Min(w, total), H: size, Text: readable, Fit: w > total})
		d.zpl = append(d.zpl, fmt.Sprintf("^FO%.0f,%.0f^A0N,%.0f,%.0f^FH^FD%s^FS", left, top, size, size, escape(readable)))
		bottom += size * 1.3
		if w > total+1 && left+w > float64(d.Width) {
			warn(e.No, "the line of text below the bars is wider than the space for it.")
		}
	}
	inside(e.No, x, y, total, bottom)
	mm := 25.4 / float64(dpi)
	if real := module * mm; real+1e-9 < lim.Module {
		warn(e.No, "the narrowest bar is %.3f mm on this printer; the site limit is %.3f mm.", real, lim.Module)
	}
	if height*mm+mm/2 < lim.Bar {
		warn(e.No, "the bars are %.1f mm high; the site limit is %.1f mm.", height*mm, lim.Bar)
	}
	if x < quiet*module || at+quiet*module > float64(d.Width) {
		warn(e.No, "the barcode has less than %.0f modules of empty space beside it.", quiet)
	}
	return nil
}

// ZPL writes the label as one format that prints copies times.
func (d Drawing) ZPL(copies int) string {
	quantity := ""
	if copies > 1 {
		quantity = fmt.Sprintf("^PQ%d", copies)
	}
	return fmt.Sprintf("^XA^CI28^LH0,0^PW%d^LL%d\n%s\n%s^XZ\n", d.Width, d.Height, strings.Join(d.zpl, "\n"), quantity)
}
