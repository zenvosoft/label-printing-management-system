package domain

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"zenvosoft.com/label-printing-management-system/internal/gs1"
	"zenvosoft.com/label-printing-management-system/internal/label"
)

var (
	reField  = regexp.MustCompile(`\{([a-z][a-z0-9_.]*)(?::([^{}]+))?\}`)
	reName   = regexp.MustCompile(`^[a-z][a-z0-9_]{0,19}$`)
	reFormat = regexp.MustCompile(`^(YYYY|YY|MMM|MM|DD|[ ./-])+$`)
	layouts  = strings.NewReplacer("YYYY", "2006", "YY", "06", "MMM", "Jan", "MM", "01", "DD", "02")
)

// reserved names have a meaning of their own in a template.
var reserved = map[string]string{
	"job": "number of the job", "order": "production order of the job", "label": "position of the label in the job",
	"labels": "labels in the job", "item": "data of the item",
}

const iso = "2006-01-02"

// formatDate writes an ISO date in a format such as DD MMM YYYY. Months are
// English and in capitals.
func formatDate(value, format string) (string, error) {
	t, err := time.Parse(iso, value)
	if err != nil {
		return "", fmt.Errorf("%q is not a date", value)
	}
	if !reFormat.MatchString(format) {
		return "", fmt.Errorf("the date format %q is not known", format)
	}
	return strings.ToUpper(t.Format(layouts.Replace(format))), nil
}

// AddMonths moves a date by months and keeps it inside the month reached:
// 31 January plus one month is the last day of February.
func AddMonths(t time.Time, months int) time.Time {
	first := time.Date(t.Year(), t.Month()+time.Month(months), 1, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(t.Day(), last)-1)
}

// calculate gives the date of a date variable: base date, plus months, plus
// days, and then the last day of that month when the input asks for it.
func (in Input) calculate(base time.Time) string {
	t := AddMonths(base, in.Months).AddDate(0, 0, in.Days)
	if in.EndOfMonth {
		t = time.Date(t.Year(), t.Month()+1, 0, 0, 0, 0, 0, time.UTC)
	}
	return t.Format(iso)
}

// data is everything that a label can show.
type data struct {
	itemCode, itemName string
	item               map[string]string
	fields             map[string]bool // keys that exist
	inputs             []Input
	values             map[string]string
	counters           map[string]int64
	job, order         string
	position, labels   int // position in the job of the label being made
	first              int // position to which counters belong
}

// number writes a counter value with leading zeros.
func (in Input) number(n int64) (string, error) {
	s := fmt.Sprintf("%0*d", in.Width, n)
	if len(s) > in.Width {
		return "", fmt.Errorf("the counter %s has no number with %d digits left", in.Name, in.Width)
	}
	return in.Prefix + s, nil
}

// value looks up one placeholder.
func (d data) value(name, format string) (string, error) {
	if key, ok := strings.CutPrefix(name, "item."); ok {
		if format != "" {
			return "", fmt.Errorf("{%s} cannot have a format", name)
		}
		switch key {
		case "code":
			return d.itemCode, nil
		case "name":
			return d.itemName, nil
		}
		if !d.fields[key] {
			return "", fmt.Errorf("there is no data field %q for {%s}", key, name)
		}
		return d.item[key], nil
	}
	switch name {
	case "job":
		return d.job, nil
	case "order":
		return d.order, nil
	case "label":
		return fmt.Sprint(d.position), nil
	case "labels":
		return fmt.Sprint(d.labels), nil
	}
	for _, in := range d.inputs {
		if in.Name != name {
			continue
		}
		switch in.Source {
		case Counter:
			return in.number(d.counters[name] + int64(d.position-d.first))
		case Date, AskDate:
			if format == "" {
				format = in.Format
			}
			return formatDate(d.values[name], format)
		}
		if format != "" {
			return "", fmt.Errorf("{%s} is not a date and cannot have a format", name)
		}
		return d.values[name], nil
	}
	return "", fmt.Errorf("the variable {%s} is not defined", name)
}

// fill replaces every placeholder of a text.
func (d data) fill(content string) (string, error) {
	var first error
	out := reField.ReplaceAllStringFunc(content, func(found string) string {
		m := reField.FindStringSubmatch(found)
		v, err := d.value(m[1], m[2])
		if err != nil && first == nil {
			first = err
		}
		return v
	})
	return out, first
}

// draw makes the label at one position.
func (d data) draw(v Version, m Media, dpi int, set Settings) (label.Drawing, error) {
	list := make([]label.Element, 0, len(v.Elements))
	for _, e := range v.Elements {
		content, err := d.fill(e.Content)
		if err != nil {
			return label.Drawing{}, fmt.Errorf("element %d: %w", e.No, err)
		}
		list = append(list, label.Element{No: e.No, Kind: e.Kind, X: e.X, Y: e.Y, W: e.W, H: e.H, Size: e.Size, Lines: e.Lines,
			Align: e.Align, Module: e.Module, Readable: e.Readable, Thick: e.Thick, Content: content})
	}
	return label.Draw(m.WidthMM, m.HeightMM, dpi, list, label.Limits{Module: set.MinModule, Bar: set.MinBar})
}

// names lists the variables that a version uses anywhere.
func (v Version) names() map[string]bool {
	out := map[string]bool{}
	for _, e := range v.Elements {
		for _, m := range reField.FindAllStringSubmatch(e.Content, -1) {
			out[m[1]] = true
		}
	}
	return out
}

// Shows reports whether an element uses a variable.
func (v Version) Shows(name string) bool { return v.names()[name] }

// Counts reports whether every label of this version is different.
func (v Version) Counts() bool {
	used := v.names()
	if used["label"] {
		return true
	}
	for _, in := range v.Inputs {
		if in.Source == Counter && used[in.Name] {
			return true
		}
	}
	return false
}

// Barcodes reports whether the version has a barcode to scan.
func (v Version) Barcodes() bool {
	for _, e := range v.Elements {
		if e.Kind != label.Text && e.Kind != label.Box {
			return true
		}
	}
	return false
}

// checkValue tests a typed value against the rules of an input.
func (in Input) checkValue(v string) error {
	switch in.Source {
	case Ask:
		n := len([]rune(v))
		switch {
		case v == "" && in.Min == 0:
			return nil
		case n < max(in.Min, 1) || n > in.Max:
			if in.Min == in.Max {
				return fmt.Errorf("%s needs exactly %d characters", in.Label, in.Max)
			}
			return fmt.Errorf("%s needs %d to %d characters", in.Label, max(in.Min, 1), in.Max)
		case in.Digits && !gs1.Digits(v):
			return fmt.Errorf("%s has digits only", in.Label)
		}
	case Choice:
		for _, c := range in.Choices {
			if c == v {
				return nil
			}
		}
		return fmt.Errorf("%s must be one of: %s", in.Label, strings.Join(in.Choices, ", "))
	case AskDate:
		if _, err := time.Parse(iso, v); err != nil {
			return fmt.Errorf("%s must be a date", in.Label)
		}
	}
	return nil
}

// example fills a template with made-up data, or with the data of an item
// when there is one.
func example(v Version, item *Item, proposed bool, fields []Field) data {
	d := data{itemCode: "ITEM-1", itemName: "Example item", item: map[string]string{}, fields: map[string]bool{}, inputs: v.Inputs,
		values: map[string]string{}, counters: map[string]int64{}, job: "J00001", order: "ORDER-1", position: 1, first: 1, labels: 100}
	for _, f := range fields {
		d.fields[f.Key] = true
		switch f.Kind {
		case KindGTIN:
			d.item[f.Key] = "09999999999994"
		case KindNumber:
			d.item[f.Key] = "100"
		case KindChoice:
			if len(f.Choices) > 0 {
				d.item[f.Key] = f.Choices[0]
			}
		default:
			d.item[f.Key] = f.Name
		}
	}
	if item != nil {
		d.itemCode, d.itemName, d.item = item.Code, item.Name, item.Values
		if proposed {
			d.itemName, d.item = item.NewName, item.NewValues
		}
	}
	now := time.Now()
	for _, in := range v.Inputs {
		switch in.Source {
		case Ask:
			// The longest value shows whether everything fits.
			d.values[in.Name] = strings.Repeat("8", in.Max)
		case Choice:
			for _, c := range in.Choices {
				if len(c) > len(d.values[in.Name]) {
					d.values[in.Name] = c
				}
			}
		case AskDate:
			d.values[in.Name] = now.Format(iso)
		case Date:
			d.values[in.Name] = in.calculate(now)
		case Counter:
			d.counters[in.Name] = 1
		}
	}
	return d
}

// checkFieldValue tests one item value against its definition.
func checkFieldValue(f Field, v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		if f.Required {
			return "", fmt.Errorf("%s is required", f.Name)
		}
		return "", nil
	}
	if len([]rune(v)) > f.Max {
		return "", fmt.Errorf("%s has at most %d characters", f.Name, f.Max)
	}
	switch f.Kind {
	case KindGTIN:
		full, err := gs1.GTIN14(v)
		if err != nil {
			return "", fmt.Errorf("%s: %w", f.Name, err)
		}
		return full, nil
	case KindNumber:
		for i, c := range v {
			if (c < '0' || c > '9') && c != '.' && c != ',' && (c != '-' || i > 0) {
				return "", fmt.Errorf("%s must be a number", f.Name)
			}
		}
	case KindChoice:
		for _, c := range f.Choices {
			if c == v {
				return v, nil
			}
		}
		return "", fmt.Errorf("%s must be one of: %s", f.Name, strings.Join(f.Choices, ", "))
	}
	return v, nil
}

// Diff is one difference between two versions or two sets of item data.
type Diff struct {
	What, Old, New string
}

func (e Element) describe() string {
	at := fmt.Sprintf("%s at %g, %g", e.Kind, e.X, e.Y)
	switch e.Kind {
	case label.Text:
		return fmt.Sprintf("%s, box %g mm, letters %g mm, lines %d, align %s: %s", at, e.W, e.Size, e.Lines, e.Align, e.Content)
	case label.Box:
		return fmt.Sprintf("%s, %g x %g mm, line %g mm", at, e.W, e.H, e.Thick)
	}
	out := fmt.Sprintf("%s, bars %g mm high, module %g mm", at, e.H, e.Module)
	if e.Readable {
		out += fmt.Sprintf(", with text %g mm", e.Size)
	}
	return out + ": " + e.Content
}

// Describe states the rule of an input in words.
func (in Input) Describe() string {
	switch in.Source {
	case Ask:
		kind := "characters"
		if in.Digits {
			kind = "digits"
		}
		if in.Min == in.Max {
			return fmt.Sprintf("typed for each job, exactly %d %s", in.Max, kind)
		}
		return fmt.Sprintf("typed for each job, %d to %d %s", in.Min, in.Max, kind)
	case Choice:
		return "chosen for each job: " + strings.Join(in.Choices, ", ")
	case AskDate:
		return "date typed for each job, shown as " + in.Format
	case Date:
		s := "base date"
		if in.Months != 0 {
			s += fmt.Sprintf(" %+d months", in.Months)
		}
		if in.Days != 0 {
			s += fmt.Sprintf(" %+d days", in.Days)
		}
		if in.EndOfMonth {
			s += ", then the end of that month"
		}
		return s + ", shown as " + in.Format
	}
	return fmt.Sprintf("new number for each label, %d digits after %q", in.Width, in.Prefix)
}

// compare lists what is different in b.
func compare(a, b Version) []Diff {
	var out []Diff
	old, new := map[int]string{}, map[int]string{}
	nos := map[int]bool{}
	for _, e := range a.Elements {
		old[e.No], nos[e.No] = e.describe(), true
	}
	for _, e := range b.Elements {
		new[e.No], nos[e.No] = e.describe(), true
	}
	var order []int
	for n := range nos {
		order = append(order, n)
	}
	sort.Ints(order)
	for _, n := range order {
		if old[n] != new[n] {
			out = append(out, Diff{fmt.Sprintf("Element %d", n), old[n], new[n]})
		}
	}
	was, is := map[string]string{}, map[string]string{}
	for _, in := range a.Inputs {
		was[in.Name] = in.Label + ": " + in.Describe()
	}
	for _, in := range b.Inputs {
		is[in.Name] = in.Label + ": " + in.Describe()
	}
	return append(out, diffMaps("Variable ", was, is)...)
}

func diffMaps(prefix string, was, is map[string]string) []Diff {
	keys := map[string]bool{}
	for k := range was {
		keys[k] = true
	}
	for k := range is {
		keys[k] = true
	}
	var order []string
	for k := range keys {
		order = append(order, k)
	}
	sort.Strings(order)
	var out []Diff
	for _, k := range order {
		if was[k] != is[k] {
			out = append(out, Diff{prefix + k, was[k], is[k]})
		}
	}
	return out
}
