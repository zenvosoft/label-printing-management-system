package domain

import (
	"slices"
	"sort"
	"strings"
	"time"

	"zenvosoft.com/label-printing-management-system/internal/platform/store"
)

// JobFilter selects jobs. Empty fields do not filter.
type JobFilter struct {
	Search   string
	Status   string // a job state, or "open"
	From, To time.Time
}

func (f JobFilter) match(r JobRow) bool {
	switch {
	case f.Status == "open" && !r.Open(), f.Status != "" && f.Status != "open" && r.Status != f.Status:
		return false
	case !f.From.IsZero() && r.CreatedAt.Before(f.From), !f.To.IsZero() && !r.CreatedAt.Before(f.To):
		return false
	case f.Search == "":
		return true
	}
	q := strings.ToLower(f.Search)
	for _, t := range []string{r.Number, r.Order, r.ItemCode, r.ItemName, r.Template.Code} {
		if strings.Contains(strings.ToLower(t), q) {
			return true
		}
	}
	for _, v := range r.Values {
		if strings.Contains(strings.ToLower(v), q) {
			return true
		}
	}
	return false
}

func (s *Service) jobRows(tx *store.Tx, f JobFilter) []JobRow {
	var out []JobRow
	for _, j := range s.jobs.List(tx, nil) {
		if r := s.jobRow(tx, j); f.match(r) {
			out = append(out, r)
		}
	}
	slices.Reverse(out)
	return out
}

// Jobs lists jobs with the newest first.
func (s *Service) Jobs(f JobFilter) ([]JobRow, error) {
	var out []JobRow
	err := s.db.View(func(tx *store.Tx) error { out = s.jobRows(tx, f); return nil })
	return out, err
}

// JobByNumber finds a job for the API.
func (s *Service) JobByNumber(number string) (JobView, error) {
	var id int64
	err := s.db.View(func(tx *store.Tx) error {
		j, ok := s.jobs.First(tx, func(j Job) bool { return same(j.Number, number) })
		if !ok {
			return store.ErrNotFound
		}
		id = j.ID
		return nil
	})
	if err != nil {
		return JobView{}, err
	}
	return s.Job(id, 0)
}

// OutputRow is a delivery with its job.
type OutputRow struct {
	Output
	Job     JobRow
	Printer Printer
}

// Outputs lists deliveries with the newest first. status may be "".
func (s *Service) Outputs(status string, from, to time.Time) ([]OutputRow, error) {
	var out []OutputRow
	err := s.db.View(func(tx *store.Tx) error {
		out = s.outputRows(tx, status, from, to)
		return nil
	})
	return out, err
}

func (s *Service) outputRows(tx *store.Tx, status string, from, to time.Time) []OutputRow {
	var out []OutputRow
	for _, o := range s.outputs.List(tx, func(o Output) bool {
		return (status == "" || o.Status == status) && (from.IsZero() || !o.CreatedAt.Before(from)) && (to.IsZero() || o.CreatedAt.Before(to))
	}) {
		j, err := s.jobs.Get(tx, o.JobID)
		if err != nil {
			continue // jobs are never deleted
		}
		p, _ := s.printers.Get(tx, o.PrinterID) // nor are printers
		out = append(out, OutputRow{o, s.jobRow(tx, j), p})
	}
	slices.Reverse(out)
	return out
}

// Dashboard is what needs attention now.
type Dashboard struct {
	Ready     bool // there is an approved template with an item
	Review    []TemplateRow
	Items     []Item
	Reprints  []JobRow
	Deliver   []OutputRow
	Jobs      []JobRow
	Printers  []PrinterRow
	Today     int // labels that came out today
	TodayJobs int
	Lost      int // difference of jobs closed in the last 30 days
}

// Dashboard collects the work that waits.
func (s *Service) Dashboard() (Dashboard, error) {
	var d Dashboard
	now := time.Now()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	err := s.db.View(func(tx *store.Tx) error {
		for _, v := range s.versions.List(tx, func(v Version) bool { return v.Status == Review || v.Status == Approved }) {
			if v.Status == Approved {
				_, used := s.items.First(tx, func(i Item) bool { return slices.Contains(i.Templates, v.TemplateID) })
				d.Ready = d.Ready || used
				continue
			}
			t, err := s.templates.Get(tx, v.TemplateID)
			if err != nil {
				return err
			}
			d.Review = append(d.Review, TemplateRow{Template: t, Pending: v})
		}
		d.Items = s.items.List(tx, func(i Item) bool { return i.Waiting })
		for _, r := range s.jobRows(tx, JobFilter{Status: "open"}) {
			if r.Status == Requested {
				d.Reprints = append(d.Reprints, r)
			} else {
				d.Jobs = append(d.Jobs, r)
			}
		}
		d.Deliver = s.outputRows(tx, OutOpen, time.Time{}, time.Time{})
		d.Printers = s.printerRows(tx, true)
		jobs := map[int64]bool{}
		for _, o := range s.outputs.List(tx, func(o Output) bool { return o.Status == Done && !o.DoneAt.Before(day) }) {
			d.Today += o.CameOut
			jobs[o.JobID] = true
		}
		d.TodayJobs = len(jobs)
		for _, j := range s.jobs.List(tx, func(j Job) bool { return j.Status == Closed && j.ClosedAt.After(day.AddDate(0, 0, -30)) }) {
			d.Lost += int(abs(j.Difference()))
		}
		return nil
	})
	return d, err
}

// Figures add up closed jobs.
type Figures struct {
	Name      string
	Jobs      int
	Reprints  int
	Issued    int
	Used      int
	Destroyed int
	Kept      int
	Lost      int // absolute differences, so that one job does not hide another
}

func (f *Figures) add(j Job) {
	f.Jobs++
	if j.Reprint() {
		f.Reprints++
	}
	f.Issued += j.Issued()
	f.Used += j.Used
	f.Destroyed += j.Destroyed
	f.Kept += j.Kept
	f.Lost += int(abs(j.Difference()))
}

// Waste is destroyed labels as a share of those issued.
func (f Figures) Waste() float64 { return share(f.Destroyed, f.Issued) }

// LostPct is unexplained labels as a share of those issued.
func (f Figures) LostPct() float64 { return share(f.Lost, f.Issued) }

func share(part, whole int) float64 {
	if whole == 0 {
		return 0
	}
	return float64(part) / float64(whole) * 100
}

// Report is the account of labels in a period, by the day a job was closed.
type Report struct {
	Total       Figures
	Templates   []Figures
	Printers    []Figures
	People      []Figures
	Differences []JobRow
	Reasons     []Reason // of reprints
	Failed      int      // deliveries that did not reach a printer
}

// Reason counts reprints with the same reason.
type Reason struct {
	Text string
	N    int
}

// Report adds up a period.
func (s *Service) Report(from, to time.Time) (Report, error) {
	var r Report
	err := s.db.View(func(tx *store.Tx) error {
		groups := [3]map[string]*Figures{{}, {}, {}}
		reasons := map[string]int{}
		for _, j := range s.jobs.List(tx, func(j Job) bool {
			return (j.Status == Closed || j.Status == Cancelled) && !j.ClosedAt.Before(from) && j.ClosedAt.Before(to)
		}) {
			if j.Issued() == 0 {
				continue
			}
			row := s.jobRow(tx, j)
			r.Total.add(j)
			for i, name := range []string{row.Template.Label(), row.Printer.Label(), j.By} {
				if groups[i][name] == nil {
					groups[i][name] = &Figures{Name: name}
				}
				groups[i][name].add(j)
			}
			if j.Difference() != 0 {
				r.Differences = append(r.Differences, row)
			}
			if j.Reprint() {
				reasons[j.Reason]++
			}
		}
		for i, list := range []*[]Figures{&r.Templates, &r.Printers, &r.People} {
			for _, f := range groups[i] {
				*list = append(*list, *f)
			}
			sort.Slice(*list, func(a, b int) bool { return (*list)[a].Name < (*list)[b].Name })
		}
		for t, n := range reasons {
			r.Reasons = append(r.Reasons, Reason{t, n})
		}
		sort.Slice(r.Reasons, func(i, j int) bool {
			return r.Reasons[i].N > r.Reasons[j].N || r.Reasons[i].N == r.Reasons[j].N && r.Reasons[i].Text < r.Reasons[j].Text
		})
		r.Failed = s.outputs.Count(tx, func(o Output) bool { return o.Status == Failed && !o.CreatedAt.Before(from) && o.CreatedAt.Before(to) })
		return nil
	})
	return r, err
}
