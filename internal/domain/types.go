// Package domain keeps label templates and the data on them under control, and
// accounts for every label that is printed.
package domain

import (
	"fmt"
	"strings"
	"time"

	"zenvosoft.com/label-printing-management-system/internal/platform/store"
)

// Settings holds the rules of the site. There is one record.
type Settings struct {
	store.Meta
	FourEyes  bool    `json:"four_eyes"`  // nobody approves or releases his own work
	DiffPct   float64 `json:"diff_pct"`   // missing labels that an operator may explain, % of those issued
	MaxLabels int     `json:"max_labels"` // most labels in one job
	MinModule float64 `json:"min_module"` // mm, warning only
	MinBar    float64 `json:"min_bar"`    // mm, warning only

	PracticePort int `json:"practice_port"` // 0 is off
}

// Media is a kind of label roll.
type Media struct {
	store.Meta
	Code     string  `json:"code"`
	Name     string  `json:"name"`
	Material string  `json:"material"`
	WidthMM  float64 `json:"width_mm"`
	HeightMM float64 `json:"height_mm"`
	Active   bool    `json:"active"`
}

// Label is the code with the size.
func (m Media) Label() string {
	return fmt.Sprintf("%s, %g x %g mm", strings.TrimSpace(m.Code+" "+m.Name), m.WidthMM, m.HeightMM)
}

// How labels leave the application.
const (
	ModeNetwork = "network" // ZPL sent to the printer
	ModeFile    = "file"    // ZPL collected by a person or a program
	ModeBrowser = "browser" // a page with one label each, printed by the browser
)

// Printer is one label printer and the roll that is in it.
type Printer struct {
	store.Meta
	Code      string    `json:"code"`
	Name      string    `json:"name"`
	Area      string    `json:"area"`
	Mode      string    `json:"mode"`
	Host      string    `json:"host"`
	Port      int       `json:"port"`
	DPI       int       `json:"dpi"`
	AskStatus bool      `json:"ask_status"` // read ~HS before sending
	MediaID   int64     `json:"media_id"`   // 0 is empty
	MediaAt   time.Time `json:"media_at"`
	MediaBy   string    `json:"media_by"`
	Problem   string    `json:"problem"` // result of the last contact
	Active    bool      `json:"active"`
}

// Label is the code and name together.
func (p Printer) Label() string { return strings.TrimSpace(p.Code + " " + p.Name) }

// Address is the network address.
func (p Printer) Address() string { return fmt.Sprintf("%s:%d", p.Host, p.Port) }

// Kinds of data field.
const (
	KindText   = "text"
	KindNumber = "number"
	KindGTIN   = "gtin"
	KindChoice = "choice"
)

// Field defines one value that every item can have.
type Field struct {
	store.Meta
	Key      string   `json:"key"`
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	Max      int      `json:"max"` // characters
	Required bool     `json:"required"`
	Choices  []string `json:"choices"`
	Active   bool     `json:"active"`
}

// Item is a product with its approved label data and, if somebody wants to
// change it, the proposed data.
type Item struct {
	store.Meta
	Code      string            `json:"code"`
	Revision  int               `json:"revision"` // 0 until the first approval
	Name      string            `json:"name"`
	Values    map[string]string `json:"values"`
	Templates []int64           `json:"templates"` // templates this item may be printed on
	Active    bool              `json:"active"`

	Waiting    bool              `json:"waiting"` // a proposal is open
	NewName    string            `json:"new_name"`
	NewValues  map[string]string `json:"new_values"`
	Reason     string            `json:"reason"`
	ProposedBy string            `json:"proposed_by"`
	ProposedAt time.Time         `json:"proposed_at"`
}

// Label is the code and the name.
func (i Item) Label() string {
	if i.Name == "" {
		return i.Code + " " + i.NewName
	}
	return i.Code + " " + i.Name
}

// ItemRevision is the data that was approved at one time.
type ItemRevision struct {
	store.Meta
	ItemID     int64             `json:"item_id"`
	Revision   int               `json:"revision"`
	Name       string            `json:"name"`
	Values     map[string]string `json:"values"`
	Reason     string            `json:"reason"`
	ProposedBy string            `json:"proposed_by"`
	ApprovedBy string            `json:"approved_by"`
}

// Template is a label design through all its versions.
type Template struct {
	store.Meta
	Code    string `json:"code"`
	Name    string `json:"name"`
	Use     string `json:"use"` // where the label goes
	MediaID int64  `json:"media_id"`
	Active  bool   `json:"active"`
}

// Label is the code and the name.
func (t Template) Label() string { return t.Code + " " + t.Name }

// Version states.
//
//	draft -> review -> approved -> superseded
//	         review -> draft (returned)
//	                   approved -> withdrawn
const (
	Draft      = "draft"
	Review     = "review"
	Approved   = "approved"
	Superseded = "superseded"
	Withdrawn  = "withdrawn"
)

// Element is one thing on the label. Content may hold {fields}.
type Element struct {
	No       int     `json:"no"` // stays the same in later versions
	Kind     string  `json:"kind"`
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	W        float64 `json:"w"`
	H        float64 `json:"h"`
	Size     float64 `json:"size"`
	Lines    int     `json:"lines"`
	Align    string  `json:"align"`
	Module   float64 `json:"module"`
	Readable bool    `json:"readable"`
	Thick    float64 `json:"thick"`
	Content  string  `json:"content"`
}

// Sources of variable data.
const (
	Ask     = "ask"     // typed for each job
	Choice  = "choice"  // chosen for each job
	AskDate = "askdate" // a date typed for each job
	Date    = "date"    // calculated from the base date of the job
	Counter = "counter" // a new number for each label
)

// Input is one variable of a template.
type Input struct {
	Name       string   `json:"name"`
	Label      string   `json:"label"`
	Source     string   `json:"source"`
	Digits     bool     `json:"digits"` // digits only
	Min        int      `json:"min"`    // fewest characters
	Max        int      `json:"max"`    // most characters
	Choices    []string `json:"choices"`
	Months     int      `json:"months"`
	Days       int      `json:"days"`
	EndOfMonth bool     `json:"end_of_month"`
	Format     string   `json:"format"` // such as DD.MM.YYYY
	Prefix     string   `json:"prefix"`
	Width      int      `json:"width"` // digits of a counter
}

// Version is one state of a template. Only drafts can be changed.
type Version struct {
	store.Meta
	TemplateID  int64     `json:"template_id"`
	No          int       `json:"no"`
	Status      string    `json:"status"`
	Elements    []Element `json:"elements"`
	Inputs      []Input   `json:"inputs"`
	Change      string    `json:"change"` // why this version exists
	Author      string    `json:"author"`
	SubmittedBy string    `json:"submitted_by"`
	DecidedBy   string    `json:"decided_by"`
	DecidedAt   time.Time `json:"decided_at"`
	Remark      string    `json:"remark"` // reason of a return or withdrawal
}

// Series is the next number of one counter. It belongs to the template, so
// that a new version goes on where the last one stopped.
type Series struct {
	store.Meta
	TemplateID int64  `json:"template_id"`
	Name       string `json:"name"`
	Next       int64  `json:"next"`
}

// Job states.
//
//	prepared -> released -> closed
//	prepared, released (nothing printed but samples) -> cancelled
//	requested -> prepared | refused, for reprints
const (
	Requested = "requested"
	Prepared  = "prepared"
	Released  = "released"
	Closed    = "closed"
	Cancelled = "cancelled"
	Refused   = "refused"
)

// Job is an order to print labels. It keeps a copy of all data, so that it
// can be shown and printed again exactly as it was.
type Job struct {
	store.Meta
	Number     string            `json:"number"`
	Order      string            `json:"order"` // production order or batch document
	ItemID     int64             `json:"item_id"`
	ItemRev    int               `json:"item_rev"`
	ItemCode   string            `json:"item_code"`
	ItemName   string            `json:"item_name"`
	ItemValues map[string]string `json:"item_values"`
	TemplateID int64             `json:"template_id"`
	VersionID  int64             `json:"version_id"`
	PrinterID  int64             `json:"printer_id"`
	Base       time.Time         `json:"base"`   // date for calculated dates
	Values     map[string]string `json:"values"` // inputs; dates as 2006-01-02
	Quantity   int               `json:"quantity"`
	First      int               `json:"first"` // position of the first label; above 1 only for reprints
	Counters   map[string]int64  `json:"counters"`
	Status     string            `json:"status"`
	Printed    int               `json:"printed"` // labels of the quantity that came out
	Samples    int               `json:"samples"`
	By         string            `json:"by"`
	ReleasedBy string            `json:"released_by"`
	ReleasedAt time.Time         `json:"released_at"`

	OriginalID int64  `json:"original_id"` // set for a reprint
	Reason     string `json:"reason"`
	DecidedBy  string `json:"decided_by"`

	Used      int       `json:"used"`
	Destroyed int       `json:"destroyed"`
	Kept      int       `json:"kept"` // left over and stored
	Note      string    `json:"note"`
	ClosedBy  string    `json:"closed_by"`
	ClosedAt  time.Time `json:"closed_at"`
}

// Reprint reports whether the job prints numbers of an older job again.
func (j Job) Reprint() bool { return j.OriginalID != 0 }

// Issued counts every label that came out of a printer for this job.
func (j Job) Issued() int { return j.Printed + j.Samples }

// Left counts labels still to print.
func (j Job) Left() int { return j.Quantity - j.Printed }

// Difference is what nobody can account for: issued less used, destroyed and
// kept. Below zero, more labels were reported than printed.
func (j Job) Difference() int { return j.Issued() - j.Used - j.Destroyed - j.Kept }

// Open reports whether work is left on the job.
func (j Job) Open() bool {
	return j.Status == Requested || j.Status == Prepared || j.Status == Released
}

// Output states.
//
//	sending -> done | failed (nothing left the application) | open (unknown)
//	open -> done, when a person says how many labels came out
const (
	Sending = "sending"
	OutOpen = "open"
	Done    = "done"
	Failed  = "failed"
)

// Output is one delivery of labels to a printer.
type Output struct {
	store.Meta
	JobID     int64     `json:"job_id"`
	PrinterID int64     `json:"printer_id"`
	Sample    bool      `json:"sample"`
	From      int       `json:"from"` // position of the first label
	Count     int       `json:"count"`
	CameOut   int       `json:"came_out"`
	Status    string    `json:"status"`
	By        string    `json:"by"`
	Problem   string    `json:"problem"`
	DoneAt    time.Time `json:"done_at"`
	DoneBy    string    `json:"done_by"`
}

// To is the position of the last label.
func (o Output) To() int { return o.From + o.Count - 1 }

func same(a, b string) bool { return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) }
