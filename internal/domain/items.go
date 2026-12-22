package domain

import (
	"encoding/csv"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"time"

	"zenvosoft.com/label-printing-management-system/internal/label"
	"zenvosoft.com/label-printing-management-system/internal/platform/audit"
	"zenvosoft.com/label-printing-management-system/internal/platform/fault"
	"zenvosoft.com/label-printing-management-system/internal/platform/store"
)

// Propose records new data for an item, or a new item when id is zero. Jobs
// go on with the approved data until a second person accepts the proposal.
func (s *Service) Propose(actor string, id int64, code, name, reason string, values map[string]string) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error {
		v, err := s.propose(tx, actor, id, code, name, reason, values)
		id = v.ID
		return err
	})
	return id, err
}

func (s *Service) propose(tx *store.Tx, actor string, id int64, code, name, reason string, values map[string]string) (Item, error) {
	clean := map[string]string{}
	for _, f := range s.activeFields(tx, true) {
		v, err := checkFieldValue(f, values[f.Key])
		if err != nil {
			return Item{}, fault.Invalid("v_"+f.Key, "%s", sentence(err))
		}
		if v != "" {
			clean[f.Key] = v
		}
	}
	if _, dup := s.items.First(tx, func(x Item) bool { return x.ID != id && same(x.Code, code) }); dup {
		return Item{}, fault.Invalid("code", "Item %s already exists.", code)
	}
	v := Item{Code: code, Active: true}
	if id != 0 {
		var err error
		if v, err = s.items.Get(tx, id); err != nil {
			return v, err
		}
		if len(diffMaps("", withName(v.Name, v.Values), withName(name, clean))) == 0 {
			return v, fault.Invalid("", "Nothing is different from the approved data.")
		}
		if v.Revision > 0 && reason == "" {
			return v, fault.Invalid("reason", "Say why the data changes.")
		}
	}
	v.Waiting, v.NewName, v.NewValues, v.Reason, v.ProposedBy, v.ProposedAt = true, name, clean, reason, actor, time.Now().UTC()
	if err := save(tx, s.items, &v, v.ID); err != nil {
		return v, err
	}
	return v, s.log.Add(tx, actor, "proposed data for", "item", v.ID, strings.TrimSpace(v.Code+" "+reason))
}

func withName(name string, values map[string]string) map[string]string {
	out := map[string]string{"name": name}
	for k, v := range values {
		out[k] = v
	}
	return out
}

// Changes lists what a proposal would change.
func (i Item) Changes() []Diff {
	return diffMaps("", withName(i.Name, i.Values), withName(i.NewName, i.NewValues))
}

// DecideItem accepts or drops proposed data. Before it is accepted, every
// label of the item is drawn with it: a barcode that cannot be made refuses
// the data here and not at the printer.
func (s *Service) DecideItem(actor string, id int64, accept bool, remark string) error {
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.items.Get(tx, id)
		if err != nil {
			return err
		}
		if !v.Waiting {
			return fault.Invalid("", "There is no proposal for item %s.", v.Code)
		}
		if !accept {
			if remark == "" {
				return fault.Invalid("remark", "Say why the proposal is dropped.")
			}
			v.clear()
			if v.Revision == 0 {
				v.Active = false
			}
			if err := s.items.Update(tx, &v); err != nil {
				return err
			}
			return s.log.Add(tx, actor, "dropped the proposal for", "item", id, remark)
		}
		if s.config(tx).FourEyes && same(actor, v.ProposedBy) {
			return fault.Invalid("", "You proposed this data. Another label manager has to approve it.")
		}
		for _, p := range s.itemLabels(tx, v, true) {
			if p.Problem != "" {
				return fault.Invalid("", "Label %s cannot be made with this data: %s", p.Template.Code, p.Problem)
			}
		}
		rev := ItemRevision{ItemID: id, Revision: v.Revision + 1, Name: v.NewName, Values: v.NewValues, Reason: v.Reason, ProposedBy: v.ProposedBy, ApprovedBy: actor}
		if err := s.revisions.Insert(tx, &rev); err != nil {
			return err
		}
		v.Revision, v.Name, v.Values, v.Active = rev.Revision, v.NewName, v.NewValues, true
		v.clear()
		if err := s.items.Update(tx, &v); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "approved data of", "item", id, fmt.Sprintf("%s revision %d", v.Code, v.Revision))
	})
}

func (i *Item) clear() {
	i.Waiting, i.NewName, i.NewValues, i.Reason, i.ProposedBy, i.ProposedAt = false, "", nil, "", "", time.Time{}
}

// SetItemActive takes an item out of use or back.
func (s *Service) SetItemActive(actor string, id int64, active bool) error {
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.items.Get(tx, id)
		if err != nil {
			return err
		}
		if active && v.Revision == 0 {
			return fault.Invalid("", "This item has no approved data.")
		}
		if j, open := s.jobs.First(tx, func(j Job) bool { return j.ItemID == id && j.Open() }); open && !active {
			return fault.Invalid("", "Job %s for this item is not finished.", j.Number)
		}
		v.Active = active
		if err := s.items.Update(tx, &v); err != nil {
			return err
		}
		what := "took out of use"
		if active {
			what = "put back into use"
		}
		return s.log.Add(tx, actor, what, "item", id, v.Code)
	})
}

// Assign allows an item on a template, or ends that.
func (s *Service) Assign(actor string, id, templateID int64, on bool) error {
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.items.Get(tx, id)
		if err != nil {
			return err
		}
		t, err := s.templates.Get(tx, templateID)
		if err != nil {
			return fault.Invalid("template_id", "Choose a template.")
		}
		at := slices.Index(v.Templates, templateID)
		if on == (at >= 0) {
			return fault.Invalid("template_id", "That is so already.")
		}
		what := "allowed template for"
		if on {
			if version, ok := s.current(tx, templateID); ok && v.Revision > 0 {
				if p := s.itemLabel(tx, v, t, version, false); p.Problem != "" {
					return fault.Invalid("template_id", "Label %s cannot be made with the data of this item: %s", t.Code, p.Problem)
				}
			}
			v.Templates = append(slices.Clone(v.Templates), templateID)
		} else {
			v.Templates = slices.Delete(slices.Clone(v.Templates), at, at+1)
			what = "removed template from"
		}
		if err := s.items.Update(tx, &v); err != nil {
			return err
		}
		return s.log.Add(tx, actor, what, "item", id, v.Code+", "+t.Code)
	})
}

// Preview is a drawn label, or the reason why it cannot be drawn.
type Preview struct {
	Template Template
	Version  Version
	Drawing  label.Drawing
	Problem  string
}

func (s *Service) itemLabel(tx *store.Tx, v Item, t Template, version Version, proposed bool) Preview {
	p := Preview{Template: t, Version: version}
	m, err := s.media.Get(tx, t.MediaID)
	if err == nil {
		p.Drawing, err = example(version, &v, proposed, s.activeFields(tx, false)).draw(version, m, 203, s.config(tx))
	}
	if err != nil {
		p.Problem = sentence(err)
	}
	return p
}

// itemLabels draws an item on every template it may use.
func (s *Service) itemLabels(tx *store.Tx, v Item, proposed bool) []Preview {
	var out []Preview
	for _, id := range v.Templates {
		t, err := s.templates.Get(tx, id)
		if err != nil {
			continue // templates are never deleted
		}
		version, ok := s.current(tx, id)
		if !ok {
			out = append(out, Preview{Template: t})
			continue
		}
		out = append(out, s.itemLabel(tx, v, t, version, proposed))
	}
	return out
}

// ItemView is everything about one item.
type ItemView struct {
	Item
	Fields    []Field
	Labels    []Preview
	NewLabels []Preview // with the proposed data
	Free      []Template
	Revisions []ItemRevision
	Jobs      []Job
	History   []audit.Entry
}

// Item returns one item with its labels.
func (s *Service) Item(id int64) (ItemView, error) {
	var v ItemView
	err := s.db.View(func(tx *store.Tx) error {
		var err error
		if v.Item, err = s.items.Get(tx, id); err != nil {
			return err
		}
		v.Fields = s.activeFields(tx, true)
		if v.Revision > 0 {
			v.Labels = s.itemLabels(tx, v.Item, false)
		}
		if v.Waiting {
			v.NewLabels = s.itemLabels(tx, v.Item, true)
		}
		v.Free = s.templates.List(tx, func(t Template) bool { return t.Active && !slices.Contains(v.Templates, t.ID) })
		v.Revisions = s.revisions.List(tx, func(r ItemRevision) bool { return r.ItemID == id })
		slices.Reverse(v.Revisions)
		v.Jobs = s.jobs.List(tx, func(j Job) bool { return j.ItemID == id })
		slices.Reverse(v.Jobs)
		v.Jobs = v.Jobs[:min(len(v.Jobs), 10)]
		v.History = s.log.For(tx, "item", id)
		return nil
	})
	return v, err
}

// Items finds items. state is "", "waiting" or "inactive".
func (s *Service) Items(search, state string) ([]Item, error) {
	var out []Item
	q := strings.ToLower(search)
	err := s.db.View(func(tx *store.Tx) error {
		out = s.items.List(tx, func(i Item) bool {
			switch state {
			case "waiting":
				if !i.Waiting {
					return false
				}
			case "inactive":
				if i.Active {
					return false
				}
			default:
				if !i.Active {
					return false
				}
			}
			if q == "" || strings.Contains(strings.ToLower(i.Label()), q) {
				return true
			}
			for _, v := range i.Values {
				if strings.Contains(strings.ToLower(v), q) {
					return true
				}
			}
			return false
		})
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out, err
}

// ImportItems reads CSV with a header line: code, name and any field keys.
// Lines without a difference are skipped. One bad line refuses the file.
func (s *Service) ImportItems(actor, text, reason string) (proposed, unchanged int, err error) {
	text = strings.ReplaceAll(strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n"), "\r", "\n")
	r := csv.NewReader(strings.NewReader(text))
	r.TrimLeadingSpace = true
	if first, _, _ := strings.Cut(text, "\n"); strings.Count(first, ";") > strings.Count(first, ",") {
		r.Comma = ';'
	}
	head, err := r.Read()
	if err != nil {
		return 0, 0, fault.Invalid("text", "The list is empty.")
	}
	err = s.db.Update(func(tx *store.Tx) error {
		known := map[string]bool{"code": true, "name": true}
		for _, f := range s.activeFields(tx, true) {
			known[f.Key] = true
		}
		col := map[string]int{}
		for i, h := range head {
			h = strings.ToLower(strings.TrimSpace(h))
			if _, dup := col[h]; !known[h] || dup {
				return fault.Invalid("text", "The column %q is not a data field or appears twice.", h)
			}
			col[h] = i
		}
		if _, ok := col["code"]; !ok {
			return fault.Invalid("text", "The first line needs a column named code.")
		}
		seen := map[string]bool{}
		for line := 2; ; line++ {
			rec, err := r.Read()
			if err == io.EOF {
				break
			}
			if err != nil {
				return fault.Invalid("text", "The list cannot be read: %v.", err)
			}
			code := strings.TrimSpace(rec[col["code"]])
			if code == "" || len([]rune(code)) > 30 {
				return fault.Invalid("text", "Line %d: the code needs 1 to 30 characters.", line)
			}
			if seen[strings.ToLower(code)] {
				return fault.Invalid("text", "Line %d: item %s appears twice.", line, code)
			}
			seen[strings.ToLower(code)] = true
			old, _ := s.items.First(tx, func(x Item) bool { return same(x.Code, code) })
			name, values := old.Name, withName("", old.Values)
			if i, ok := col["name"]; ok {
				name = strings.TrimSpace(rec[i])
			}
			delete(values, "name")
			for k, i := range col {
				if k != "code" && k != "name" {
					values[k] = strings.TrimSpace(rec[i])
				}
			}
			if name == "" || len([]rune(name)) > 100 {
				return fault.Invalid("text", "Line %d: the name needs 1 to 100 characters.", line)
			}
			// Compare in the stored form, so that a GTIN-13 equals its 14 digits.
			for _, f := range s.activeFields(tx, true) {
				v, err := checkFieldValue(f, values[f.Key])
				if err != nil {
					return fault.Invalid("text", "Line %d: %s", line, sentence(err))
				}
				if delete(values, f.Key); v != "" {
					values[f.Key] = v
				}
			}
			if old.Revision > 0 && len(diffMaps("", withName(old.Name, old.Values), withName(name, values))) == 0 {
				unchanged++
				continue
			}
			if _, err := s.propose(tx, actor, old.ID, code, name, reason, values); err != nil {
				if f, ok := fault.As(err); ok {
					return fault.Invalid("text", "Line %d: %s", line, f.Message)
				}
				return err
			}
			proposed++
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	return proposed, unchanged, nil
}
