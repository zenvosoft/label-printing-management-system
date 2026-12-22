package domain

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"zenvosoft.com/label-printing-management-system/internal/label"
	"zenvosoft.com/label-printing-management-system/internal/platform/audit"
	"zenvosoft.com/label-printing-management-system/internal/platform/fault"
	"zenvosoft.com/label-printing-management-system/internal/platform/store"
)

// SaveTemplate adds a template with an empty first draft, or changes its name.
func (s *Service) SaveTemplate(actor string, v Template) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.templates.First(tx, func(x Template) bool { return x.ID != v.ID && same(x.Code, v.Code) }); dup {
			return fault.Invalid("code", "Template %s already exists.", v.Code)
		}
		if m, err := s.media.Get(tx, v.MediaID); err != nil || !m.Active && v.ID == 0 {
			return fault.Invalid("media_id", "Choose a label stock that is in use.")
		}
		what := verb(v.ID)
		if v.ID == 0 {
			v.Active = true
		} else {
			old, err := s.templates.Get(tx, v.ID)
			if err != nil {
				return err
			}
			if old.MediaID != v.MediaID {
				if _, had := s.versions.First(tx, func(x Version) bool { return x.TemplateID == v.ID && x.Status != Draft }); had {
					return fault.Invalid("media_id", "A version for this label stock was submitted already. Add a new template for another stock.")
				}
			}
			if j, open := s.jobs.First(tx, func(j Job) bool { return j.TemplateID == v.ID && j.Open() }); open && !v.Active {
				return fault.Invalid("", "Job %s with this template is not finished.", j.Number)
			}
			v.Meta = old.Meta
		}
		if err := save(tx, s.templates, &v, v.ID); err != nil {
			return err
		}
		if what == "added" {
			first := Version{TemplateID: v.ID, No: 1, Status: Draft, Author: actor, Change: "First version"}
			if err := s.versions.Insert(tx, &first); err != nil {
				return err
			}
		}
		return s.log.Add(tx, actor, what, "template", v.ID, v.Label())
	})
	return v.ID, err
}

// current returns the approved version of a template.
func (s *Service) current(tx *store.Tx, templateID int64) (Version, bool) {
	return s.versions.First(tx, func(v Version) bool { return v.TemplateID == templateID && v.Status == Approved })
}

// NewVersion copies the newest version of a template into a new draft.
func (s *Service) NewVersion(actor string, templateID int64, change string) (int64, error) {
	var id int64
	err := s.db.Update(func(tx *store.Tx) error {
		t, err := s.templates.Get(tx, templateID)
		if err != nil {
			return err
		}
		all := s.versions.List(tx, func(v Version) bool { return v.TemplateID == templateID })
		last := all[len(all)-1]
		for _, v := range all {
			if v.Status == Draft || v.Status == Review {
				return fault.Invalid("", "Version %d is not decided yet. Change that one.", v.No)
			}
		}
		if from, ok := s.current(tx, templateID); ok {
			last.Elements, last.Inputs = from.Elements, from.Inputs
		}
		v := Version{TemplateID: templateID, No: last.No + 1, Status: Draft, Author: actor, Change: change, Elements: slices.Clone(last.Elements), Inputs: slices.Clone(last.Inputs)}
		if err := s.versions.Insert(tx, &v); err != nil {
			return err
		}
		id = v.ID
		return s.log.Add(tx, actor, "began version of", "template", templateID, fmt.Sprintf("%s v%d: %s", t.Code, v.No, change))
	})
	return id, err
}

func (s *Service) draft(tx *store.Tx, id int64) (Version, error) {
	v, err := s.versions.Get(tx, id)
	if err != nil {
		return v, err
	}
	if v.Status != Draft {
		return v, fault.Invalid("", "Version %d is %s. Only a draft can be changed; begin a new version.", v.No, v.Status)
	}
	return v, nil
}

// SaveElement adds an element when e.No is zero and replaces it otherwise.
func (s *Service) SaveElement(actor string, versionID int64, e Element) error {
	if e.Kind != label.Box && strings.TrimSpace(e.Content) == "" {
		return fault.Invalid("content", "Enter what the element shows.")
	}
	if e.Kind == label.Text && (e.W <= 0 || e.Size <= 0) {
		return fault.Invalid("w", "A text needs a width and a letter height.")
	}
	if e.Kind == label.Box && (e.W <= 0 || e.H <= 0) {
		return fault.Invalid("w", "A box needs a width and a height.")
	}
	if e.Kind != label.Box && e.Kind != label.Text && (e.H <= 0 || e.Module <= 0) {
		return fault.Invalid("h", "A barcode needs a height and a narrowest bar.")
	}
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.draft(tx, versionID)
		if err != nil {
			return err
		}
		v.Elements = slices.Clone(v.Elements)
		what := "changed"
		if e.No == 0 {
			what = "added"
			for _, x := range v.Elements {
				e.No = max(e.No, x.No)
			}
			e.No++
			v.Elements = append(v.Elements, e)
		} else {
			i := slices.IndexFunc(v.Elements, func(x Element) bool { return x.No == e.No })
			if i < 0 {
				return store.ErrNotFound
			}
			v.Elements[i] = e
		}
		// Unknown variables and impossible barcodes are found at once.
		if err := s.try(tx, v); err != nil {
			return fault.Invalid("content", "%s", sentence(err))
		}
		if err := s.versions.Update(tx, &v); err != nil {
			return err
		}
		return s.log.Add(tx, actor, what+" element of", "template", v.TemplateID, fmt.Sprintf("v%d element %d: %s", v.No, e.No, e.describe()))
	})
}

// try draws a version with example data.
func (s *Service) try(tx *store.Tx, v Version) error {
	t, err := s.templates.Get(tx, v.TemplateID)
	if err != nil {
		return err
	}
	m, err := s.media.Get(tx, t.MediaID)
	if err != nil {
		return err
	}
	_, err = example(v, nil, false, s.activeFields(tx, true)).draw(v, m, 203, s.config(tx))
	return err
}

// DeleteElement removes an element from a draft.
func (s *Service) DeleteElement(actor string, versionID int64, no int) error {
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.draft(tx, versionID)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(v.Elements, func(x Element) bool { return x.No == no })
		if i < 0 {
			return store.ErrNotFound
		}
		v.Elements = slices.Delete(slices.Clone(v.Elements), i, i+1)
		if err := s.versions.Update(tx, &v); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "removed element of", "template", v.TemplateID, fmt.Sprintf("v%d element %d", v.No, no))
	})
}

// SaveInput adds or replaces a variable of a draft. old is the name before
// the change, or "".
func (s *Service) SaveInput(actor string, versionID int64, old string, in Input) error {
	if !reName.MatchString(in.Name) {
		return fault.Invalid("name", "The name begins with a small letter and has at most 20 small letters, digits or _.")
	}
	if what, taken := reserved[in.Name]; taken {
		return fault.Invalid("name", "{%s} already means: %s.", in.Name, what)
	}
	switch in.Source {
	case Ask:
		if in.Max < 1 || in.Min > in.Max {
			return fault.Invalid("max", "Enter the most characters, not less than the fewest.")
		}
	case Choice:
		if len(in.Choices) == 0 {
			return fault.Invalid("choices", "Enter the values to choose from, separated by commas.")
		}
	case AskDate, Date:
		if !reFormat.MatchString(in.Format) {
			return fault.Invalid("format", "Write the format with DD, MM or MMM, YY or YYYY, spaces, points, strokes or hyphens.")
		}
	case Counter:
		if in.Width < 1 {
			return fault.Invalid("width", "Enter how many digits the counter has.")
		}
	}
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.draft(tx, versionID)
		if err != nil {
			return err
		}
		v.Inputs = slices.Clone(v.Inputs)
		at := slices.IndexFunc(v.Inputs, func(x Input) bool { return x.Name == old })
		if old != "" && at < 0 {
			return store.ErrNotFound
		}
		if i := slices.IndexFunc(v.Inputs, func(x Input) bool { return x.Name == in.Name }); i >= 0 && i != at {
			return fault.Invalid("name", "The variable %s already exists.", in.Name)
		}
		if at < 0 {
			v.Inputs = append(v.Inputs, in)
		} else {
			v.Inputs[at] = in
		}
		if err := s.try(tx, v); err != nil {
			return fault.Invalid("name", "%s", sentence(err))
		}
		if in.Source == Counter {
			if _, ok := s.counter(tx, v.TemplateID, in.Name); !ok {
				if err := s.series.Insert(tx, &Series{TemplateID: v.TemplateID, Name: in.Name, Next: 1}); err != nil {
					return err
				}
			}
		}
		if err := s.versions.Update(tx, &v); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "set variable of", "template", v.TemplateID, fmt.Sprintf("v%d {%s} %s", v.No, in.Name, in.Describe()))
	})
}

// DeleteInput removes a variable that no element uses.
func (s *Service) DeleteInput(actor string, versionID int64, name string) error {
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.draft(tx, versionID)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(v.Inputs, func(x Input) bool { return x.Name == name })
		if i < 0 {
			return store.ErrNotFound
		}
		if v.names()[name] {
			return fault.Invalid("", "An element shows {%s}. Change the element first.", name)
		}
		v.Inputs = slices.Delete(slices.Clone(v.Inputs), i, i+1)
		if err := s.versions.Update(tx, &v); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "removed variable of", "template", v.TemplateID, fmt.Sprintf("v%d {%s}", v.No, name))
	})
}

func (s *Service) counter(tx *store.Tx, templateID int64, name string) (Series, bool) {
	return s.series.First(tx, func(x Series) bool { return x.TemplateID == templateID && x.Name == name })
}

// SetCounter raises the next number of a counter, for example to go on after
// the last number of an older system. It never goes back.
func (s *Service) SetCounter(actor string, templateID int64, name string, next int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		c, ok := s.counter(tx, templateID, name)
		if !ok {
			return fault.Invalid("name", "Choose a counter.")
		}
		if next <= c.Next {
			return fault.Invalid("next", "The next number is %d. A counter only goes up, so that no number appears twice.", c.Next)
		}
		old := c.Next
		c.Next = next
		if err := s.series.Update(tx, &c); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "raised counter of", "template", templateID, fmt.Sprintf("{%s} from %d to %d", name, old, next))
	})
}

// Submit gives a draft to another manager for approval. It is drawn for every
// item that may use it.
func (s *Service) Submit(actor string, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.draft(tx, id)
		if err != nil {
			return err
		}
		if len(v.Elements) == 0 {
			return fault.Invalid("", "The label is empty.")
		}
		if err := s.fits(tx, v); err != nil {
			return err
		}
		v.Status, v.SubmittedBy, v.Remark = Review, actor, ""
		if err := s.versions.Update(tx, &v); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "submitted version of", "template", v.TemplateID, fmt.Sprintf("v%d: %s", v.No, v.Change))
	})
}

// fits refuses a version that cannot be drawn for one of its items.
func (s *Service) fits(tx *store.Tx, v Version) error {
	if err := s.try(tx, v); err != nil {
		return fault.Invalid("", "The label cannot be made: %v.", err)
	}
	t, err := s.templates.Get(tx, v.TemplateID)
	if err != nil {
		return err
	}
	for _, i := range s.items.List(tx, func(i Item) bool {
		return i.Active && i.Revision > 0 && slices.Contains(i.Templates, v.TemplateID)
	}) {
		if p := s.itemLabel(tx, i, t, v, false); p.Problem != "" {
			return fault.Invalid("", "The label cannot be made for item %s: %s", i.Code, p.Problem)
		}
	}
	return nil
}

// Decide approves a submitted version or returns it to its author.
func (s *Service) Decide(actor string, id int64, approve bool, remark string) error {
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.versions.Get(tx, id)
		if err != nil {
			return err
		}
		if v.Status != Review {
			return fault.Invalid("", "Version %d does not wait for approval.", v.No)
		}
		v.DecidedBy, v.DecidedAt, v.Remark = actor, time.Now().UTC(), remark
		what := "approved version of"
		if approve {
			if s.config(tx).FourEyes && (same(actor, v.Author) || same(actor, v.SubmittedBy)) {
				return fault.Invalid("", "You worked on this version. Another label manager has to approve it.")
			}
			if err := s.fits(tx, v); err != nil {
				return err
			}
			if old, ok := s.current(tx, v.TemplateID); ok {
				old.Status = Superseded
				if err := s.versions.Update(tx, &old); err != nil {
					return err
				}
			}
			v.Status = Approved
		} else {
			if remark == "" {
				return fault.Invalid("remark", "Say what has to change.")
			}
			v.Status, what = Draft, "returned version of"
		}
		if err := s.versions.Update(tx, &v); err != nil {
			return err
		}
		return s.log.Add(tx, actor, what, "template", v.TemplateID, strings.TrimSpace(fmt.Sprintf("v%d %s", v.No, remark)))
	})
}

// Withdraw stops every job that uses an approved or superseded version.
func (s *Service) Withdraw(actor string, id int64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.versions.Get(tx, id)
		if err != nil {
			return err
		}
		if v.Status != Approved && v.Status != Superseded {
			return fault.Invalid("", "Version %d was never in use.", v.No)
		}
		v.Status, v.Remark, v.DecidedBy, v.DecidedAt = Withdrawn, reason, actor, time.Now().UTC()
		if err := s.versions.Update(tx, &v); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "withdrew version of", "template", v.TemplateID, fmt.Sprintf("v%d: %s", v.No, reason))
	})
}

// TemplateRow is a template in a list.
type TemplateRow struct {
	Template
	Media   Media
	Current Version // approved, or empty
	Pending Version // draft or in review, or empty
	Items   int
}

// Templates lists templates by code.
func (s *Service) Templates(search string, all bool) ([]TemplateRow, error) {
	var out []TemplateRow
	err := s.db.View(func(tx *store.Tx) error {
		used := map[int64]int{}
		for _, i := range s.items.List(tx, func(i Item) bool { return i.Active }) {
			for _, t := range i.Templates {
				used[t]++
			}
		}
		for _, t := range s.templates.List(tx, func(t Template) bool {
			return (t.Active || all) && strings.Contains(strings.ToLower(t.Label()+" "+t.Use), strings.ToLower(search))
		}) {
			r, err := s.templateRow(tx, t)
			if err != nil {
				return err
			}
			r.Items = used[t.ID]
			out = append(out, r)
		}
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out, err
}

func (s *Service) templateRow(tx *store.Tx, t Template) (TemplateRow, error) {
	r := TemplateRow{Template: t}
	var err error
	if r.Media, err = s.media.Get(tx, t.MediaID); err != nil {
		return r, err
	}
	r.Current, _ = s.current(tx, t.ID)
	r.Pending, _ = s.versions.First(tx, func(v Version) bool { return v.TemplateID == t.ID && (v.Status == Draft || v.Status == Review) })
	return r, nil
}

// TemplateView is everything about one template.
type TemplateView struct {
	TemplateRow
	Versions []Version
	Counters []Series
	Used     []Item
	Preview  Preview
	History  []audit.Entry
}

// Template returns one template with its versions.
func (s *Service) Template(id int64) (TemplateView, error) {
	var v TemplateView
	err := s.db.View(func(tx *store.Tx) error {
		t, err := s.templates.Get(tx, id)
		if err != nil {
			return err
		}
		if v.TemplateRow, err = s.templateRow(tx, t); err != nil {
			return err
		}
		v.Versions = s.versions.List(tx, func(x Version) bool { return x.TemplateID == id })
		slices.Reverse(v.Versions)
		v.Counters = s.series.List(tx, func(x Series) bool { return x.TemplateID == id })
		v.Used = s.items.List(tx, func(i Item) bool { return i.Active && slices.Contains(i.Templates, id) })
		v.Items = len(v.Used)
		if v.Current.ID != 0 {
			v.Preview = s.preview(tx, t, v.Current, 0, 203)
		}
		v.History = s.log.For(tx, "template", id)
		return nil
	})
	return v, err
}

// preview draws a version with the data of an item, of the first item that
// uses it, or with example data.
func (s *Service) preview(tx *store.Tx, t Template, v Version, itemID int64, dpi int) Preview {
	p := Preview{Template: t, Version: v}
	var item *Item
	if i, err := s.items.Get(tx, itemID); err == nil && i.Revision > 0 {
		item = &i
	} else if i, ok := s.items.First(tx, func(i Item) bool { return i.Active && i.Revision > 0 && slices.Contains(i.Templates, t.ID) }); ok {
		item = &i
	}
	m, err := s.media.Get(tx, t.MediaID)
	if err == nil {
		p.Drawing, err = example(v, item, false, s.activeFields(tx, false)).draw(v, m, dpi, s.config(tx))
	}
	if err != nil {
		p.Problem = sentence(err)
	}
	return p
}

// VersionView is one version with its picture and what is new in it.
type VersionView struct {
	Version
	Template Template
	Media    Media
	Fields   []Field
	Used     []Item
	Preview  Preview
	Before   Version // the version it is compared with
	Diffs    []Diff
	Stopped  []Job // jobs that cannot go on when this version is approved
}

// Version returns one version, drawn with the data of an item.
func (s *Service) Version(id, itemID int64, dpi int) (VersionView, error) {
	var v VersionView
	err := s.db.View(func(tx *store.Tx) error {
		var err error
		if v.Version, err = s.versions.Get(tx, id); err != nil {
			return err
		}
		if v.Template, err = s.templates.Get(tx, v.TemplateID); err != nil {
			return err
		}
		if v.Media, err = s.media.Get(tx, v.Template.MediaID); err != nil {
			return err
		}
		v.Fields = s.activeFields(tx, true)
		v.Used = s.items.List(tx, func(i Item) bool { return i.Active && i.Revision > 0 && slices.Contains(i.Templates, v.TemplateID) })
		v.Preview = s.preview(tx, v.Template, v.Version, itemID, dpi)
		// A draft is compared with the version in use, an old one with the one before.
		if cur, ok := s.current(tx, v.TemplateID); ok && cur.No < v.No {
			v.Before = cur
		} else if prev, ok := s.versions.First(tx, func(x Version) bool { return x.TemplateID == v.TemplateID && x.No == v.No-1 }); ok {
			v.Before = prev
		}
		if v.Before.ID != 0 {
			v.Diffs = compare(v.Before, v.Version)
		}
		if v.Status == Draft || v.Status == Review {
			v.Stopped = s.jobs.List(tx, func(j Job) bool { return j.TemplateID == v.TemplateID && j.Open() && !j.Reprint() })
		}
		return nil
	})
	return v, err
}
