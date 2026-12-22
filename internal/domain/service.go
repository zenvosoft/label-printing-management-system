package domain

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"zenvosoft.com/label-printing-management-system/internal/platform/audit"
	"zenvosoft.com/label-printing-management-system/internal/platform/fault"
	"zenvosoft.com/label-printing-management-system/internal/platform/store"
	"zenvosoft.com/label-printing-management-system/internal/printer"
)

// Service is the entry point to all operations.
type Service struct {
	db        *store.DB
	log       *audit.Log
	settings  *store.Table[Settings, *Settings]
	media     *store.Table[Media, *Media]
	printers  *store.Table[Printer, *Printer]
	fields    *store.Table[Field, *Field]
	items     *store.Table[Item, *Item]
	revisions *store.Table[ItemRevision, *ItemRevision]
	templates *store.Table[Template, *Template]
	versions  *store.Table[Version, *Version]
	series    *store.Table[Series, *Series]
	jobs      *store.Table[Job, *Job]
	outputs   *store.Table[Output, *Output]

	sending sync.Mutex // one delivery at a time, because the network is used outside a transaction

	mu       sync.Mutex // guards practice
	practice *printer.Practice
}

// Actor is the person or program that asks.
type Actor struct {
	Name    string
	Manager bool
}

// New registers the tables.
func New(db *store.DB, log *audit.Log) *Service {
	return &Service{
		db: db, log: log,
		settings:  store.NewTable[Settings](db, "settings"),
		media:     store.NewTable[Media](db, "media"),
		printers:  store.NewTable[Printer](db, "printers"),
		fields:    store.NewTable[Field](db, "fields"),
		items:     store.NewTable[Item](db, "items"),
		revisions: store.NewTable[ItemRevision](db, "item_revisions"),
		templates: store.NewTable[Template](db, "templates"),
		versions:  store.NewTable[Version](db, "versions"),
		series:    store.NewTable[Series](db, "series"),
		jobs:      store.NewTable[Job](db, "jobs"),
		outputs:   store.NewTable[Output](db, "outputs"),
	}
}

// Start opens the practice printer and settles deliveries that were under way
// when the application stopped: nobody knows how many labels came out, so a
// person has to say it.
func (s *Service) Start(context.Context) error {
	set, err := s.Settings()
	if err != nil {
		return err
	}
	if err := s.startPractice(set.PracticePort); err != nil {
		return fmt.Errorf("practice printer: %w", err)
	}
	return s.db.Update(func(tx *store.Tx) error {
		for _, o := range s.outputs.List(tx, func(o Output) bool { return o.Status == Sending }) {
			o.Status, o.Problem = OutOpen, "The application stopped while it was sending."
			if err := s.outputs.Update(tx, &o); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Service) config(tx *store.Tx) Settings {
	if v, ok := s.settings.First(tx, nil); ok {
		return v
	}
	return Settings{FourEyes: true, DiffPct: 1, MaxLabels: 10000, MinModule: 0.25, MinBar: 12}
}

// Settings returns the rules of the site.
func (s *Service) Settings() (Settings, error) {
	var v Settings
	err := s.db.View(func(tx *store.Tx) error { v = s.config(tx); return nil })
	return v, err
}

// Practice returns the practice printer, or nil when it is off.
func (s *Service) Practice() *printer.Practice {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.practice
}

func (s *Service) startPractice(port int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var next *printer.Practice
	if port != 0 {
		var err error
		if next, err = printer.StartPractice(port); err != nil {
			return err
		}
	}
	if s.practice != nil {
		s.practice.Close()
	}
	s.practice = next
	return nil
}

// SaveSettings changes the rules of the site, and restarts the practice
// printer when its port is new.
func (s *Service) SaveSettings(actor string, v Settings) error {
	old, err := s.Settings()
	if err != nil {
		return err
	}
	if v.PracticePort != old.PracticePort {
		if err := s.startPractice(v.PracticePort); err != nil {
			return fault.Invalid("practice_port", "The practice printer cannot use port %d: it is taken.", v.PracticePort)
		}
	}
	return s.db.Update(func(tx *store.Tx) error {
		v.Meta = s.config(tx).Meta
		if err := save(tx, s.settings, &v, v.ID); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "changed", "settings", v.ID, fmt.Sprintf("second person %t, difference %g %%, at most %d labels, module %g mm, bars %g mm, practice port %d",
			v.FourEyes, v.DiffPct, v.MaxLabels, v.MinModule, v.MinBar, v.PracticePort))
	})
}

// save inserts a record without ID and updates any other.
func save[T any, P interface {
	*T
	GetMeta() *store.Meta
}](tx *store.Tx, t *store.Table[T, P], v P, id int64) error {
	if id == 0 {
		return t.Insert(tx, v)
	}
	return t.Update(tx, v)
}

func verb(id int64) string {
	if id == 0 {
		return "added"
	}
	return "changed"
}

// SaveMedia adds or changes a kind of roll.
func (s *Service) SaveMedia(actor string, v Media) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.media.First(tx, func(x Media) bool { return x.ID != v.ID && same(x.Code, v.Code) }); dup {
			return fault.Invalid("code", "Label stock %s already exists.", v.Code)
		}
		what := verb(v.ID)
		if v.ID == 0 {
			v.Active = true
		} else {
			old, err := s.media.Get(tx, v.ID)
			if err != nil {
				return err
			}
			v.Meta = old.Meta
			if t, used := s.templates.First(tx, func(t Template) bool { return t.MediaID == v.ID }); used {
				if old.WidthMM != v.WidthMM || old.HeightMM != v.HeightMM {
					return fault.Invalid("width_mm", "Template %s was designed for this size. Add a new label stock for another size.", t.Code)
				}
				if !v.Active && t.Active {
					return fault.Invalid("", "Template %s still uses this label stock.", t.Code)
				}
			}
		}
		if err := save(tx, s.media, &v, v.ID); err != nil {
			return err
		}
		return s.log.Add(tx, actor, what, "label stock", v.ID, v.Label())
	})
	return v.ID, err
}

// MediaList lists the kinds of roll by code.
func (s *Service) MediaList(activeOnly bool) ([]Media, error) {
	var out []Media
	err := s.db.View(func(tx *store.Tx) error {
		out = s.media.List(tx, func(m Media) bool { return m.Active || !activeOnly })
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out, err
}

// MediaByID returns one kind of roll.
func (s *Service) MediaByID(id int64) (Media, error) { return get(s, s.media, id) }

func get[T any, P interface {
	*T
	GetMeta() *store.Meta
}](s *Service, t *store.Table[T, P], id int64) (T, error) {
	var v T
	err := s.db.View(func(tx *store.Tx) error {
		var err error
		v, err = t.Get(tx, id)
		return err
	})
	return v, err
}

// SavePrinter adds or changes a printer.
func (s *Service) SavePrinter(actor string, v Printer) (int64, error) {
	if v.Mode == ModeNetwork && (v.Host == "" || strings.ContainsAny(v.Host, " /:@")) {
		return 0, fault.Invalid("host", "Enter the address of the printer as a name or IPv4 address, without port.")
	}
	if v.Mode == ModeNetwork && v.Port == 0 {
		return 0, fault.Invalid("port", "Enter the port of the printer.")
	}
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.printers.First(tx, func(x Printer) bool { return x.ID != v.ID && same(x.Code, v.Code) }); dup {
			return fault.Invalid("code", "Printer %s already exists.", v.Code)
		}
		what := verb(v.ID)
		if v.ID == 0 {
			v.Active = true
		} else {
			old, err := s.printers.Get(tx, v.ID)
			if err != nil {
				return err
			}
			if o, open := s.outputs.First(tx, func(o Output) bool { return o.PrinterID == v.ID && (o.Status == Sending || o.Status == OutOpen) }); open && (old.Mode != v.Mode || old.DPI != v.DPI || !v.Active) {
				return fault.Invalid("", "Delivery %d to this printer is not confirmed yet.", o.ID)
			}
			v.Meta, v.MediaID, v.MediaAt, v.MediaBy, v.Problem = old.Meta, old.MediaID, old.MediaAt, old.MediaBy, old.Problem
			if v.Mode != ModeNetwork || v.Host != old.Host || v.Port != old.Port {
				v.Problem = ""
			}
		}
		if err := save(tx, s.printers, &v, v.ID); err != nil {
			return err
		}
		return s.log.Add(tx, actor, what, "printer", v.ID, v.Label())
	})
	return v.ID, err
}

// PrinterRow is a printer with the roll in it.
type PrinterRow struct {
	Printer
	Media Media
}

// MediaKey is the value of the loaded roll in a select box.
func (p PrinterRow) MediaKey() string {
	if p.MediaID == 0 {
		return ""
	}
	return fmt.Sprint(p.MediaID)
}

// Printers lists printers by code.
func (s *Service) Printers(activeOnly bool) ([]PrinterRow, error) {
	var out []PrinterRow
	err := s.db.View(func(tx *store.Tx) error {
		out = s.printerRows(tx, activeOnly)
		return nil
	})
	return out, err
}

func (s *Service) printerRows(tx *store.Tx, activeOnly bool) []PrinterRow {
	var out []PrinterRow
	for _, p := range s.printers.List(tx, func(p Printer) bool { return p.Active || !activeOnly }) {
		m, _ := s.media.Get(tx, p.MediaID) // an empty printer has no media
		out = append(out, PrinterRow{p, m})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out
}

// PrinterByID returns one printer.
func (s *Service) PrinterByID(id int64) (Printer, error) { return get(s, s.printers, id) }

// LoadMedia records which roll is in a printer. Zero means empty.
func (s *Service) LoadMedia(actor string, id, mediaID int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		p, err := s.printers.Get(tx, id)
		if err != nil {
			return err
		}
		text := "empty"
		if mediaID != 0 {
			m, err := s.media.Get(tx, mediaID)
			if err != nil || !m.Active {
				return fault.Invalid("media_id", "Choose a label stock that is in use.")
			}
			text = m.Label()
		}
		p.MediaID, p.MediaAt, p.MediaBy = mediaID, time.Now().UTC(), actor
		if err := s.printers.Update(tx, &p); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "changed the roll", "printer", id, text)
	})
}

// CheckPrinter asks a network printer for its status.
func (s *Service) CheckPrinter(id int64) (string, error) {
	p, err := s.PrinterByID(id)
	if err != nil {
		return "", err
	}
	if p.Mode != ModeNetwork {
		return "", fault.Invalid("", "The application has no connection to this printer.")
	}
	status, err := printer.Read(p.Address(), wait)
	problem := status.Problem()
	if err != nil {
		problem = sentence(err)
	}
	return problem, s.setProblem(id, problem)
}

func (s *Service) setProblem(id int64, problem string) error {
	return s.db.Update(func(tx *store.Tx) error {
		p, err := s.printers.Get(tx, id)
		if err != nil || p.Problem == problem {
			return err
		}
		p.Problem = problem
		return s.printers.Update(tx, &p)
	})
}

func sentence(err error) string {
	t := err.Error()
	return strings.ToUpper(t[:1]) + t[1:] + "."
}

// SaveField adds or changes the definition of a data field. The key never
// changes, because templates refer to it.
func (s *Service) SaveField(actor string, v Field) (int64, error) {
	if !reName.MatchString(v.Key) || v.Key == "code" || v.Key == "name" {
		return 0, fault.Invalid("key", "The key begins with a small letter and has at most 20 small letters, digits or _. The keys code and name are taken.")
	}
	if v.Kind == KindChoice && len(v.Choices) == 0 {
		return 0, fault.Invalid("choices", "Enter the values to choose from, separated by commas.")
	}
	err := s.db.Update(func(tx *store.Tx) error {
		what := verb(v.ID)
		if _, dup := s.fields.First(tx, func(x Field) bool { return x.ID != v.ID && x.Key == v.Key }); dup {
			return fault.Invalid("key", "The field %s already exists.", v.Key)
		}
		if v.ID == 0 {
			v.Active = true
		} else {
			old, err := s.fields.Get(tx, v.ID)
			if err != nil {
				return err
			}
			v.Meta, v.Key = old.Meta, old.Key
			if !v.Active {
				if x, used := s.versions.First(tx, func(x Version) bool { return x.Status == Approved && x.names()["item."+v.Key] }); used {
					t, err := s.templates.Get(tx, x.TemplateID)
					if err != nil {
						return err
					}
					return fault.Invalid("", "Template %s shows this field.", t.Code)
				}
			}
		}
		if err := save(tx, s.fields, &v, v.ID); err != nil {
			return err
		}
		return s.log.Add(tx, actor, what, "data field", v.ID, v.Key+" "+v.Name)
	})
	return v.ID, err
}

// Fields lists the definitions in the order they were added.
func (s *Service) Fields(activeOnly bool) ([]Field, error) {
	var out []Field
	err := s.db.View(func(tx *store.Tx) error { out = s.activeFields(tx, activeOnly); return nil })
	return out, err
}

func (s *Service) activeFields(tx *store.Tx, activeOnly bool) []Field {
	return s.fields.List(tx, func(f Field) bool { return f.Active || !activeOnly })
}

// FieldByID returns one definition.
func (s *Service) FieldByID(id int64) (Field, error) { return get(s, s.fields, id) }
