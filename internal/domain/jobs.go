package domain

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"zenvosoft.com/label-printing-management-system/internal/gs1"
	"zenvosoft.com/label-printing-management-system/internal/label"
	"zenvosoft.com/label-printing-management-system/internal/platform/audit"
	"zenvosoft.com/label-printing-management-system/internal/platform/fault"
	"zenvosoft.com/label-printing-management-system/internal/platform/store"
	"zenvosoft.com/label-printing-management-system/internal/printer"
)

const (
	wait     = 5 * time.Second // for a printer to answer
	maxBatch = 1000            // labels in one delivery
)

func (s *Service) nextNumber(tx *store.Tx) string {
	last := int64(0)
	if list := s.jobs.List(tx, nil); len(list) > 0 {
		last = list[len(list)-1].ID
	}
	return fmt.Sprintf("J%05d", last+1)
}

// CreateJob prepares a job. values holds what was typed; missing calculated
// dates are filled in, and every value is tested by drawing the label.
func (s *Service) CreateJob(a Actor, v Job) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error {
		set := s.config(tx)
		if v.Quantity < 1 || v.Quantity > set.MaxLabels {
			return fault.Invalid("quantity", "The quantity must be between 1 and %d.", set.MaxLabels)
		}
		item, err := s.items.Get(tx, v.ItemID)
		if err != nil || !item.Active || item.Revision == 0 {
			return fault.Invalid("item_id", "Choose an item with approved data.")
		}
		if !slices.Contains(item.Templates, v.TemplateID) {
			return fault.Invalid("template_id", "Item %s may not be printed on this template.", item.Code)
		}
		t, err := s.templates.Get(tx, v.TemplateID)
		if err != nil || !t.Active {
			return fault.Invalid("template_id", "The template is not in use.")
		}
		version, ok := s.current(tx, t.ID)
		if !ok {
			return fault.Invalid("template_id", "Template %s has no approved version.", t.Code)
		}
		if p, err := s.printers.Get(tx, v.PrinterID); err != nil || !p.Active {
			return fault.Invalid("printer_id", "Choose a printer that is in use.")
		}
		typed := v.Values
		v.Values = map[string]string{}
		v.Counters = map[string]int64{}
		for _, in := range version.Inputs {
			switch in.Source {
			case Counter:
				continue
			case Date:
				v.Values[in.Name] = in.calculate(v.Base)
				continue
			}
			value := strings.TrimSpace(typed[in.Name])
			if err := in.checkValue(value); err != nil {
				return fault.Invalid("v_"+in.Name, "%s", sentence(err))
			}
			v.Values[in.Name] = value
		}
		for name := range typed {
			if !slices.ContainsFunc(version.Inputs, func(in Input) bool { return in.Name == name && in.Source != Counter && in.Source != Date }) {
				return fault.Invalid("", "The template does not ask for a value named %q.", name)
			}
		}
		v.Number, v.Status, v.First, v.By = s.nextNumber(tx), Prepared, 1, a.Name
		v.VersionID, v.ItemRev, v.ItemCode, v.ItemName, v.ItemValues = version.ID, item.Revision, item.Code, item.Name, maps.Clone(item.Values)
		if _, err := s.drawJob(tx, v, version, 1, 203); err != nil {
			return fault.Invalid("", "The label cannot be made: %v.", err)
		}
		if err := s.jobs.Insert(tx, &v); err != nil {
			return err
		}
		return s.log.Add(tx, a.Name, "prepared", "job", v.ID, fmt.Sprintf("%s: %d x %s for %s", v.Number, v.Quantity, t.Code, item.Code))
	})
	return v.ID, err
}

// drawJob draws the label at a position from the copies in the job.
func (s *Service) drawJob(tx *store.Tx, j Job, v Version, position, dpi int) (label.Drawing, error) {
	t, err := s.templates.Get(tx, j.TemplateID)
	if err != nil {
		return label.Drawing{}, err
	}
	m, err := s.media.Get(tx, t.MediaID)
	if err != nil {
		return label.Drawing{}, err
	}
	d := data{itemCode: j.ItemCode, itemName: j.ItemName, item: j.ItemValues, fields: map[string]bool{}, inputs: v.Inputs, values: j.Values,
		counters: map[string]int64{}, job: j.Number, order: j.Order, position: position, first: 1, labels: j.Quantity}
	for _, f := range s.activeFields(tx, false) {
		d.fields[f.Key] = true
	}
	// Before numbers are taken, the picture shows those that would come next.
	for _, in := range v.Inputs {
		if in.Source != Counter {
			continue
		}
		if n, ok := j.Counters[in.Name]; ok {
			d.counters[in.Name] = n
		} else if c, ok := s.counter(tx, j.TemplateID, in.Name); ok {
			d.counters[in.Name] = c.Next
		}
	}
	if j.Reprint() {
		o, err := s.jobs.Get(tx, j.OriginalID)
		if err != nil {
			return label.Drawing{}, err
		}
		d.job, d.labels = o.Number, o.Quantity // the reprint is the same label
	}
	return d.draw(v, m, dpi, s.config(tx))
}

// Reprint asks for labels of an older job again, with the same numbers.
func (s *Service) Reprint(a Actor, originalID int64, from, to int, printerID int64, reason string) (int64, error) {
	var id int64
	err := s.db.Update(func(tx *store.Tx) error {
		o, err := s.jobs.Get(tx, originalID)
		if err != nil {
			return err
		}
		if o.Reprint() {
			return fault.Invalid("", "Reprint from the original job, not from a reprint.")
		}
		if o.Printed == 0 {
			return fault.Invalid("", "Job %s has printed nothing.", o.Number)
		}
		if from < 1 || to < from || to > o.Printed {
			return fault.Invalid("to", "Choose labels between 1 and %d.", o.Printed)
		}
		v, err := s.versions.Get(tx, o.VersionID)
		if err != nil {
			return err
		}
		if v.Status == Withdrawn {
			return fault.Invalid("", "Version %d of the template was withdrawn: %s", v.No, v.Remark)
		}
		if p, err := s.printers.Get(tx, printerID); err != nil || !p.Active {
			return fault.Invalid("printer_id", "Choose a printer that is in use.")
		}
		j := o
		j.Meta = store.Meta{}
		j.Number, j.Status, j.OriginalID, j.Reason, j.By, j.PrinterID = s.nextNumber(tx), Requested, o.ID, reason, a.Name, printerID
		j.First, j.Quantity, j.Printed, j.Samples = from, to-from+1, 0, 0
		j.ReleasedBy, j.ReleasedAt, j.Used, j.Destroyed, j.Kept, j.Note, j.ClosedBy, j.ClosedAt, j.DecidedBy = "", time.Time{}, 0, 0, 0, "", "", time.Time{}, ""
		if err := s.jobs.Insert(tx, &j); err != nil {
			return err
		}
		id = j.ID
		return s.log.Add(tx, a.Name, "requested reprint", "job", j.ID, fmt.Sprintf("%s: labels %d to %d of %s, %s", j.Number, from, to, o.Number, reason))
	})
	return id, err
}

// DecideReprint allows or refuses a reprint. Two labels with one number are a
// risk, so a second person decides.
func (s *Service) DecideReprint(a Actor, id int64, allow bool, remark string) error {
	return s.change(a, id, func(tx *store.Tx, j *Job) (string, string, error) {
		if j.Status != Requested {
			return "", "", fault.Invalid("", "This job does not wait for a decision.")
		}
		if allow && s.config(tx).FourEyes && same(a.Name, j.By) {
			return "", "", fault.Invalid("", "You asked for this reprint. Another label manager has to allow it.")
		}
		j.DecidedBy = a.Name
		if allow {
			j.Status = Prepared
			return "allowed reprint", remark, nil
		}
		if remark == "" {
			return "", "", fault.Invalid("remark", "Say why the reprint is refused.")
		}
		j.Status, j.Note = Refused, remark
		return "refused reprint", remark, nil
	})
}

// change runs one step on a job in a transaction and writes the audit trail.
func (s *Service) change(a Actor, id int64, step func(tx *store.Tx, j *Job) (action, detail string, err error)) error {
	return s.db.Update(func(tx *store.Tx) error {
		j, err := s.jobs.Get(tx, id)
		if err != nil {
			return err
		}
		action, detail, err := step(tx, &j)
		if err != nil {
			return err
		}
		if err := s.jobs.Update(tx, &j); err != nil {
			return err
		}
		return s.log.Add(tx, a.Name, action, "job", id, strings.TrimSpace(j.Number+" "+detail))
	})
}

// obstacle says why a job may not print now, or "".
func (s *Service) obstacle(tx *store.Tx, j Job) string {
	v, err := s.versions.Get(tx, j.VersionID)
	if err != nil {
		return "The template version is missing."
	}
	t, err := s.templates.Get(tx, j.TemplateID)
	if err != nil {
		return "The template is missing."
	}
	switch {
	case v.Status == Withdrawn:
		return fmt.Sprintf("Version %d of template %s was withdrawn: %s", v.No, t.Code, v.Remark)
	case v.Status != Approved && !j.Reprint():
		return fmt.Sprintf("Version %d of template %s is no longer the approved one. Cancel this job or close it, and prepare a new one.", v.No, t.Code)
	}
	if i, err := s.items.Get(tx, j.ItemID); err == nil && i.Revision != j.ItemRev && !j.Reprint() {
		return fmt.Sprintf("The data of item %s changed to revision %d. Cancel this job or close it, and prepare a new one.", i.Code, i.Revision)
	}
	p, err := s.printers.Get(tx, j.PrinterID)
	if err != nil || !p.Active {
		return "The printer is not in use."
	}
	if p.MediaID != t.MediaID {
		m, err := s.media.Get(tx, t.MediaID)
		if err != nil {
			return "The label stock is missing."
		}
		return fmt.Sprintf("Printer %s needs the roll %s.", p.Code, m.Label())
	}
	if o, open := s.outputs.First(tx, func(o Output) bool { return o.JobID == j.ID && (o.Status == OutOpen || o.Status == Sending) }); open {
		return fmt.Sprintf("Say first how many labels of delivery %d came out.", o.ID)
	}
	return ""
}

// Print sends labels, or makes them ready to be collected. A sample is the
// first label of the job; it has to be checked before the rest is printed.
func (s *Service) Print(a Actor, id int64, sample bool, count int) (Output, error) {
	s.sending.Lock()
	defer s.sending.Unlock()
	var (
		o   Output
		p   Printer
		zpl string
	)
	err := s.db.Update(func(tx *store.Tx) error {
		j, err := s.jobs.Get(tx, id)
		if err != nil {
			return err
		}
		if want := map[bool]string{true: Prepared, false: Released}[sample]; j.Status != want {
			if sample {
				return fault.Invalid("", "A first label is printed while the job is prepared. It is %s.", j.Status)
			}
			return fault.Invalid("", "Labels are printed after the first label was released. The job is %s.", j.Status)
		}
		if why := s.obstacle(tx, j); why != "" {
			return fault.Invalid("", "%s", why)
		}
		from := j.First
		if sample {
			count = 1
		} else {
			from += j.Printed
			if j.Left() == 0 {
				return fault.Invalid("", "All %d labels are printed. Ask for a reprint if some are missing.", j.Quantity)
			}
			if count == 0 {
				count = min(j.Left(), maxBatch)
			}
			if count < 1 || count > j.Left() || count > maxBatch {
				return fault.Invalid("count", "Print between 1 and %d labels at a time.", min(j.Left(), maxBatch))
			}
		}
		if err := s.reserve(tx, a, &j); err != nil {
			return err
		}
		if p, err = s.printers.Get(tx, j.PrinterID); err != nil {
			return err
		}
		o = Output{JobID: id, PrinterID: p.ID, Sample: sample, From: from, Count: count, Status: OutOpen, By: a.Name}
		if p.Mode == ModeNetwork {
			o.Status = Sending
		}
		if zpl, err = s.zpl(tx, j, o, p.DPI); err != nil {
			return fault.Invalid("", "The label cannot be made: %v.", err)
		}
		if err := s.outputs.Insert(tx, &o); err != nil {
			return err
		}
		what := "printed"
		if sample {
			what = "printed first label"
		}
		return s.log.Add(tx, a.Name, what, "job", id, fmt.Sprintf("%s labels %d to %d, printer %s", j.Number, o.From, o.To(), p.Code))
	})
	if err != nil || p.Mode != ModeNetwork {
		return o, err
	}

	sent, failure := printer.Send(p.Address(), zpl, p.AskStatus, wait)
	problem := ""
	if failure != nil {
		problem = sentence(failure)
	}
	err = s.db.Update(func(tx *store.Tx) error {
		if o, err = s.outputs.Get(tx, o.ID); err != nil {
			return err
		}
		o.Problem = problem
		switch {
		case failure == nil:
			return s.settle(tx, "", &o, o.Count)
		case sent:
			o.Status = OutOpen
		default:
			o.Status, o.DoneAt = Failed, time.Now().UTC()
		}
		return s.outputs.Update(tx, &o)
	})
	if err == nil {
		err = s.setProblem(p.ID, problem)
	}
	if err == nil && failure != nil {
		err = fault.Invalid("", "%s", problem)
	}
	return o, err
}

// reserve takes the counter numbers for the whole job. They are used up even
// if the job is cancelled later.
func (s *Service) reserve(tx *store.Tx, a Actor, j *Job) error {
	v, err := s.versions.Get(tx, j.VersionID)
	if err != nil {
		return err
	}
	counters := maps.Clone(j.Counters)
	if counters == nil {
		counters = map[string]int64{}
	}
	taken := []string{}
	for _, in := range v.Inputs {
		if _, have := counters[in.Name]; have || in.Source != Counter {
			continue
		}
		c, ok := s.counter(tx, j.TemplateID, in.Name)
		if !ok {
			return fault.Invalid("", "The counter %s is missing.", in.Name)
		}
		first, last := c.Next, c.Next+int64(j.Quantity)-1
		if _, err := in.number(last); err != nil {
			return fault.Invalid("", "%s", sentence(err))
		}
		counters[in.Name], c.Next = first, last+1
		if err := s.series.Update(tx, &c); err != nil {
			return err
		}
		taken = append(taken, fmt.Sprintf("{%s} %d to %d", in.Name, first, last))
	}
	if len(taken) == 0 {
		return nil
	}
	j.Counters = counters
	if err := s.jobs.Update(tx, j); err != nil {
		return err
	}
	return s.log.Add(tx, a.Name, "took numbers for", "job", j.ID, j.Number+" "+strings.Join(taken, ", "))
}

// zpl writes all labels of a delivery. Equal labels are one format with a
// quantity.
func (s *Service) zpl(tx *store.Tx, j Job, o Output, dpi int) (string, error) {
	v, err := s.versions.Get(tx, j.VersionID)
	if err != nil {
		return "", err
	}
	if !v.Counts() {
		d, err := s.drawJob(tx, j, v, o.From, dpi)
		return d.ZPL(o.Count), err
	}
	var b strings.Builder
	for i := o.From; i <= o.To(); i++ {
		d, err := s.drawJob(tx, j, v, i, dpi)
		if err != nil {
			return "", err
		}
		b.WriteString(d.ZPL(1))
	}
	return b.String(), nil
}

// settle books how many labels of a delivery came out.
func (s *Service) settle(tx *store.Tx, by string, o *Output, cameOut int) error {
	j, err := s.jobs.Get(tx, o.JobID)
	if err != nil {
		return err
	}
	if o.Sample {
		j.Samples += cameOut
	} else {
		j.Printed += cameOut
	}
	if err := s.jobs.Update(tx, &j); err != nil {
		return err
	}
	o.Status, o.CameOut, o.DoneAt, o.DoneBy = Done, cameOut, time.Now().UTC(), by
	return s.outputs.Update(tx, o)
}

// Confirm says how many labels of an open delivery came out. The rest is
// printed again by the next delivery.
func (s *Service) Confirm(a Actor, outputID int64, cameOut int) (jobID int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		o, err := s.outputs.Get(tx, outputID)
		if err != nil {
			return err
		}
		jobID = o.JobID
		if o.Status != OutOpen {
			return fault.Invalid("", "Delivery %d is settled already.", o.ID)
		}
		if cameOut < 0 || cameOut > o.Count {
			return fault.Invalid("came_out", "Enter a number from 0 to %d.", o.Count)
		}
		if err := s.settle(tx, a.Name, &o, cameOut); err != nil {
			return err
		}
		return s.log.Add(tx, a.Name, "confirmed", "job", o.JobID, fmt.Sprintf("delivery %d: %d of %d labels came out", o.ID, cameOut, o.Count))
	})
	return jobID, err
}

// Release records that somebody compared the first label with the job. When
// the label has a barcode, its content must be scanned from the label.
func (s *Service) Release(a Actor, id int64, scan string) error {
	return s.change(a, id, func(tx *store.Tx, j *Job) (string, string, error) {
		if j.Status != Prepared || j.Samples == 0 {
			return "", "", fault.Invalid("", "Print a first label before you release the job.")
		}
		if why := s.obstacle(tx, *j); why != "" {
			return "", "", fault.Invalid("", "%s", why)
		}
		if s.config(tx).FourEyes && same(a.Name, j.By) {
			return "", "", fault.Invalid("", "You prepared this job. Another person has to compare the first label.")
		}
		v, err := s.versions.Get(tx, j.VersionID)
		if err != nil {
			return "", "", err
		}
		d, err := s.drawJob(tx, *j, v, j.First, 203)
		if err != nil {
			return "", "", err
		}
		if len(d.Codes) > 0 && !slices.ContainsFunc(d.Codes, func(c string) bool { return sameCode(c, scan) }) {
			if scan == "" {
				return "", "", fault.Invalid("scan", "Scan a barcode of the first label.")
			}
			return "", "", fault.Invalid("scan", "The scan %q is not on this label. Check the roll, the job and the label.", scan)
		}
		j.Status, j.ReleasedBy, j.ReleasedAt = Released, a.Name, time.Now().UTC()
		return "released first label", "", nil
	})
}

// sameCode compares a scan with the readable content of a barcode. Scanners
// may add a symbology prefix, and send the GS1 separators instead of brackets.
func sameCode(want, scan string) bool {
	scan = strings.TrimSpace(scan)
	if scan == want {
		return true
	}
	if strings.HasPrefix(want, "(") {
		if e, err := gs1.Parse(scan); err == nil {
			return gs1.Readable(e) == want
		}
		return false
	}
	for _, p := range []string{"]C0", "]E0"} {
		if rest, ok := strings.CutPrefix(scan, p); ok {
			return rest == want
		}
	}
	return false
}

// CancelJob ends a job that has printed nothing but samples.
func (s *Service) CancelJob(a Actor, id int64, reason string) error {
	return s.change(a, id, func(tx *store.Tx, j *Job) (string, string, error) {
		if !j.Open() {
			return "", "", fault.Invalid("", "The job is %s.", j.Status)
		}
		if j.Printed > 0 {
			return "", "", fault.Invalid("", "%d labels are printed. Close the job and account for them.", j.Printed)
		}
		if o, open := s.outputs.First(tx, func(o Output) bool { return o.JobID == id && (o.Status == OutOpen || o.Status == Sending) }); open {
			return "", "", fault.Invalid("", "Say first how many labels of delivery %d came out.", o.ID)
		}
		j.Status, j.Note, j.ClosedBy, j.ClosedAt = Cancelled, reason, a.Name, time.Now().UTC()
		j.Destroyed = j.Samples
		return "cancelled", reason, nil
	})
}

// Close accounts for every label. A small difference needs an explanation; a
// larger one needs a label manager as well.
func (s *Service) Close(a Actor, id int64, used, destroyed, kept int, note string) error {
	return s.change(a, id, func(tx *store.Tx, j *Job) (string, string, error) {
		if j.Status != Released {
			return "", "", fault.Invalid("", "Only a released job can be closed. It is %s.", j.Status)
		}
		if o, open := s.outputs.First(tx, func(o Output) bool { return o.JobID == id && (o.Status == OutOpen || o.Status == Sending) }); open {
			return "", "", fault.Invalid("", "Say first how many labels of delivery %d came out.", o.ID)
		}
		j.Used, j.Destroyed, j.Kept, j.Note = used, destroyed, kept, note
		diff := j.Difference()
		if (diff != 0 || j.Left() > 0) && note == "" {
			if diff != 0 {
				return "", "", fault.Invalid("note", "%d labels were issued and %d are accounted for. Explain the difference.", j.Issued(), used+destroyed+kept)
			}
			return "", "", fault.Invalid("note", "%d labels of the quantity were not printed. Say why.", j.Left())
		}
		if limit := s.config(tx).DiffPct; !a.Manager && abs(diff)*100 > limit*float64(j.Issued()) {
			return "", "", fault.Invalid("", "The difference of %d labels is more than %g %% of the %d issued. A label manager has to close the job.", diff, limit, j.Issued())
		}
		j.Status, j.ClosedBy, j.ClosedAt = Closed, a.Name, time.Now().UTC()
		return "closed", fmt.Sprintf("issued %d, used %d, destroyed %d, kept %d, difference %d. %s", j.Issued(), used, destroyed, kept, diff, note), nil
	})
}

func abs(n int) float64 {
	if n < 0 {
		n = -n
	}
	return float64(n)
}

// JobRow is a job in a list.
type JobRow struct {
	Job
	Template Template
	Version  Version
	Printer  Printer
}

func (s *Service) jobRow(tx *store.Tx, j Job) JobRow {
	r := JobRow{Job: j}
	// These records are never deleted, so an error cannot happen here.
	r.Template, _ = s.templates.Get(tx, j.TemplateID)
	r.Version, _ = s.versions.Get(tx, j.VersionID)
	r.Printer, _ = s.printers.Get(tx, j.PrinterID)
	return r
}

// Value is a line of job data.
type Value struct{ Name, Text string }

// JobView is everything about one job.
type JobView struct {
	JobRow
	Original Job
	Reprints []Job
	Media    Media
	Data     []Value
	Obstacle string
	Preview  Preview
	Position int // label shown in the preview
	Outputs  []Output
	OpenOut  Output // delivery to confirm, or empty
	History  []audit.Entry
}

// Total is the number of labels that the first label up to the last cover.
func (v JobView) Last() int { return v.First + v.Quantity - 1 }

// Job returns one job, drawn at a position.
func (s *Service) Job(id int64, position int) (JobView, error) {
	var v JobView
	err := s.db.View(func(tx *store.Tx) error {
		j, err := s.jobs.Get(tx, id)
		if err != nil {
			return err
		}
		v.JobRow = s.jobRow(tx, j)
		if v.Media, err = s.media.Get(tx, v.Template.MediaID); err != nil {
			return err
		}
		v.Position = min(max(position, j.First), v.Last())
		v.Preview = Preview{Template: v.Template, Version: v.Version}
		if v.Preview.Drawing, err = s.drawJob(tx, j, v.Version, v.Position, max(v.Printer.DPI, 203)); err != nil {
			v.Preview.Problem = sentence(err)
		}
		for _, in := range v.Version.Inputs {
			text := j.Values[in.Name]
			switch in.Source {
			case Date, AskDate:
				if t, err := formatDate(text, in.Format); err == nil {
					text = t
				}
			case Counter:
				first, ok := j.Counters[in.Name]
				if !ok {
					text = "taken when the first label is printed"
					break
				}
				a, err1 := in.number(first + int64(j.First-1))
				b, err2 := in.number(first + int64(v.Last()-1))
				if err1 == nil && err2 == nil {
					text = a + " to " + b
				}
			}
			v.Data = append(v.Data, Value{in.Label, text})
		}
		if j.Open() {
			v.Obstacle = s.obstacle(tx, j)
		}
		if j.Reprint() {
			if v.Original, err = s.jobs.Get(tx, j.OriginalID); err != nil {
				return err
			}
		}
		v.Reprints = s.jobs.List(tx, func(x Job) bool { return x.OriginalID == id })
		v.Outputs = s.outputs.List(tx, func(o Output) bool { return o.JobID == id })
		for _, o := range v.Outputs {
			if o.Status == OutOpen {
				v.OpenOut = o
			}
		}
		v.History = s.log.For(tx, "job", id)
		return nil
	})
	return v, err
}

// Sheet is a delivery that waits to be printed by a browser or collected as
// a file. After it is confirmed it cannot be opened again: a second copy
// needs a reprint.
type Sheet struct {
	Output  Output
	Job     Job
	Printer Printer
	Media   Media
	Labels  []label.Drawing
}

// Sheet draws the labels of an open delivery.
func (s *Service) Sheet(outputID int64) (Sheet, error) {
	var v Sheet
	err := s.db.View(func(tx *store.Tx) error {
		j, p, err := s.openOutput(tx, outputID, &v.Output)
		if err != nil {
			return err
		}
		v.Job, v.Printer = j, p
		version, err := s.versions.Get(tx, j.VersionID)
		if err != nil {
			return err
		}
		t, err := s.templates.Get(tx, j.TemplateID)
		if err != nil {
			return err
		}
		if v.Media, err = s.media.Get(tx, t.MediaID); err != nil {
			return err
		}
		for i := v.Output.From; i <= v.Output.To(); i++ {
			d, err := s.drawJob(tx, j, version, i, p.DPI)
			if err != nil {
				return err
			}
			v.Labels = append(v.Labels, d)
		}
		return nil
	})
	return v, err
}

func (s *Service) openOutput(tx *store.Tx, id int64, o *Output) (j Job, p Printer, err error) {
	if *o, err = s.outputs.Get(tx, id); err != nil {
		return j, p, err
	}
	if o.Status != OutOpen {
		return j, p, fault.Invalid("", "Delivery %d is settled. Ask for a reprint if you need these labels again.", id)
	}
	if j, err = s.jobs.Get(tx, o.JobID); err != nil {
		return j, p, err
	}
	p, err = s.printers.Get(tx, o.PrinterID)
	return j, p, err
}

// OutputZPL returns the ZPL of an open delivery.
func (s *Service) OutputZPL(id int64) (string, error) {
	var out string
	err := s.db.View(func(tx *store.Tx) error {
		var o Output
		j, p, err := s.openOutput(tx, id, &o)
		if err != nil {
			return err
		}
		out, err = s.zpl(tx, j, o, p.DPI)
		return err
	})
	return out, err
}
