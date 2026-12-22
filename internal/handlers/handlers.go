// Package handlers connects HTTP routes to the label service.
package handlers

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"zenvosoft.com/label-printing-management-system/internal/domain"
	"zenvosoft.com/label-printing-management-system/internal/platform/auth"
	"zenvosoft.com/label-printing-management-system/internal/platform/fault"
	"zenvosoft.com/label-printing-management-system/internal/platform/web"
	"zenvosoft.com/label-printing-management-system/internal/printer"
)

type handler struct{ svc *domain.Service }

// Register adds every route of the application.
func Register(app *web.App, svc *domain.Service) {
	h := &handler{svc: svc}

	app.Page("GET /dashboard", auth.Viewer, h.dashboard)

	app.Page("GET /jobs", auth.Viewer, h.jobs)
	app.Page("GET /jobs.csv", auth.Viewer, h.jobsCSV)
	app.Page("GET /jobs/new", auth.Operator, h.jobForm)
	app.Page("POST /jobs/new", auth.Operator, h.jobSave)
	app.Page("GET /jobs/{id}", auth.Viewer, h.job)
	app.Page("POST /jobs/{id}/sample", auth.Operator, h.jobSample)
	app.Page("POST /jobs/{id}/release", auth.Operator, h.jobRelease)
	app.Page("POST /jobs/{id}/print", auth.Operator, h.jobPrint)
	app.Page("POST /jobs/{id}/close", auth.Operator, h.jobClose)
	app.Page("POST /jobs/{id}/cancel", auth.Operator, h.jobCancel)
	app.Page("POST /jobs/{id}/reprint", auth.Operator, h.jobReprint)
	app.Page("POST /jobs/{id}/allow", auth.Supervisor, h.jobAllow)
	app.Page("POST /jobs/{id}/refuse", auth.Supervisor, h.jobRefuse)
	app.Page("GET /outputs/{id}", auth.Operator, h.sheet)
	app.Page("GET /outputs/{id}/zpl", auth.Operator, h.sheetFile)
	app.Page("POST /outputs/{id}/confirm", auth.Operator, h.confirm)

	app.Page("GET /items", auth.Viewer, h.items)
	app.Page("GET /items/new", auth.Operator, h.itemForm)
	app.Page("POST /items/new", auth.Operator, h.itemSave)
	app.Page("GET /items/import", auth.Operator, h.itemImportForm)
	app.Page("POST /items/import", auth.Operator, h.itemImport)
	app.Page("GET /items/{id}", auth.Viewer, h.item)
	app.Page("GET /items/{id}/edit", auth.Operator, h.itemForm)
	app.Page("POST /items/{id}/edit", auth.Operator, h.itemSave)
	app.Page("POST /items/{id}/approve", auth.Supervisor, h.itemApprove)
	app.Page("POST /items/{id}/drop", auth.Supervisor, h.itemDrop)
	app.Page("POST /items/{id}/active", auth.Supervisor, h.itemActive)
	app.Page("POST /items/{id}/template", auth.Supervisor, h.itemTemplate)

	app.Page("GET /templates", auth.Viewer, h.templates)
	app.Page("GET /templates/new", auth.Supervisor, h.templateForm)
	app.Page("POST /templates/new", auth.Supervisor, h.templateSave)
	app.Page("GET /templates/{id}", auth.Viewer, h.template)
	app.Page("GET /templates/{id}/edit", auth.Supervisor, h.templateForm)
	app.Page("POST /templates/{id}/edit", auth.Supervisor, h.templateSave)
	app.Page("POST /templates/{id}/version", auth.Supervisor, h.versionNew)
	app.Page("POST /templates/{id}/counter", auth.Supervisor, h.counter)
	app.Page("GET /versions/{id}", auth.Viewer, h.version)
	app.Page("GET /versions/{id}/zpl", auth.Viewer, h.versionZPL)
	app.Page("POST /versions/{id}/submit", auth.Supervisor, h.versionSubmit)
	app.Page("POST /versions/{id}/approve", auth.Supervisor, h.versionApprove)
	app.Page("POST /versions/{id}/return", auth.Supervisor, h.versionReturn)
	app.Page("POST /versions/{id}/withdraw", auth.Supervisor, h.versionWithdraw)
	app.Page("GET /versions/{id}/elements/new", auth.Supervisor, h.elementForm)
	app.Page("POST /versions/{id}/elements/new", auth.Supervisor, h.elementSave)
	app.Page("GET /versions/{id}/elements/{no}", auth.Supervisor, h.elementForm)
	app.Page("POST /versions/{id}/elements/{no}", auth.Supervisor, h.elementSave)
	app.Page("POST /versions/{id}/elements/{no}/delete", auth.Supervisor, h.elementDelete)
	app.Page("GET /versions/{id}/variables/new", auth.Supervisor, h.inputForm)
	app.Page("POST /versions/{id}/variables/new", auth.Supervisor, h.inputSave)
	app.Page("GET /versions/{id}/variables/{no}", auth.Supervisor, h.inputForm)
	app.Page("POST /versions/{id}/variables/{no}", auth.Supervisor, h.inputSave)
	app.Page("POST /versions/{id}/variables/{no}/delete", auth.Supervisor, h.inputDelete)

	app.Page("GET /printers", auth.Viewer, h.printers)
	app.Page("GET /printers/new", auth.Supervisor, h.printerForm)
	app.Page("POST /printers/new", auth.Supervisor, h.printerSave)
	app.Page("GET /printers/{id}/edit", auth.Supervisor, h.printerForm)
	app.Page("POST /printers/{id}/edit", auth.Supervisor, h.printerSave)
	app.Page("POST /printers/{id}/media", auth.Operator, h.printerMedia)
	app.Page("POST /printers/{id}/check", auth.Operator, h.printerCheck)
	app.Page("GET /practice", auth.Viewer, h.practice)
	app.Page("POST /practice", auth.Operator, h.practiceSet)
	app.Page("GET /media/new", auth.Supervisor, h.mediaForm)
	app.Page("POST /media/new", auth.Supervisor, h.mediaSave)
	app.Page("GET /media/{id}/edit", auth.Supervisor, h.mediaForm)
	app.Page("POST /media/{id}/edit", auth.Supervisor, h.mediaSave)
	app.Page("GET /fields", auth.Viewer, h.fields)
	app.Page("GET /fields/new", auth.Supervisor, h.fieldForm)
	app.Page("POST /fields/new", auth.Supervisor, h.fieldSave)
	app.Page("GET /fields/{id}/edit", auth.Supervisor, h.fieldForm)
	app.Page("POST /fields/{id}/edit", auth.Supervisor, h.fieldSave)

	app.Page("GET /reports", auth.Viewer, h.reports)
	app.Page("GET /reports/deliveries.csv", auth.Viewer, h.deliveriesCSV)
	app.Page("GET /settings", auth.Supervisor, h.settings)
	app.Page("POST /settings", auth.Supervisor, h.settingsSave)

	h.registerAPI(app)
}

func actor(c *web.Ctx) domain.Actor {
	return domain.Actor{Name: c.Actor(), Manager: c.User.Can(auth.Supervisor)}
}

// formFault turns the errors of a small form into one message, for forms that
// have no page of their own to show again.
func formFault(f *web.Form) error {
	msgs := make([]string, 0, len(f.Errors))
	for _, m := range f.Errors {
		msgs = append(msgs, m)
	}
	sort.Strings(msgs)
	return fault.Invalid("", "%s", strings.Join(msgs, " "))
}

// act runs a button for the record in the path and goes to a page.
func act(c *web.Ctx, do func(id int64) error, to, message string) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	if err := do(id); err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf(to, id), "ok", message)
}

// text reads one field of a small form.
func text(c *web.Ctx, name, label string, required bool) (string, error) {
	f := c.Form()
	v := f.Text(name, label, 300, required)
	if !f.OK() {
		return "", formFault(f)
	}
	return v, nil
}

func number(v float64) string {
	if v == 0 {
		return ""
	}
	return web.FormatFloat(v)
}

func whole(v int) string { return web.IDString(int64(v)) }

func queryInt(c *web.Ctx, name string) int64 {
	n, _ := strconv.ParseInt(c.Query(name), 10, 64) // a bad value means no filter
	return n
}

func list(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (h *handler) dashboard(c *web.Ctx) error {
	d, err := h.svc.Dashboard()
	if err != nil {
		return err
	}
	return c.Render("dashboard", "Dashboard", d)
}

// ---- printers and label stock

type printersData struct {
	Printers []domain.PrinterRow
	Media    []domain.Media
	Choices  []web.Option
}

func mediaOptions(all []domain.Media) []web.Option {
	var out []web.Option
	for _, m := range all {
		if m.Active {
			out = append(out, web.Option{Value: web.IDString(m.ID), Label: m.Label()})
		}
	}
	return out
}

func (h *handler) printers(c *web.Ctx) error {
	p, err := h.svc.Printers(false)
	if err != nil {
		return err
	}
	m, err := h.svc.MediaList(false)
	if err != nil {
		return err
	}
	return c.Render("printers", "Printers and label stock", printersData{p, m, mediaOptions(m)})
}

var (
	modeOptions = []web.Option{
		{Value: domain.ModeNetwork, Label: "ZPL printer in the network (TCP)"},
		{Value: domain.ModeBrowser, Label: "Any printer, through the browser"},
		{Value: domain.ModeFile, Label: "ZPL file or API, sent by another program"},
	}
	dpiOptions = []web.Option{{Value: "203", Label: "203 dpi (8 dots/mm)"}, {Value: "300", Label: "300 dpi (12 dots/mm)"}, {Value: "600", Label: "600 dpi (24 dots/mm)"}}
)

type formData struct {
	F     *web.Form
	Title string
	ID    int64
	A, B  []web.Option
}

func (h *handler) printerForm(c *web.Ctx) error {
	if c.R.PathValue("id") == "" {
		return h.printerPage(c, web.NewForm(map[string]string{"mode": domain.ModeNetwork, "port": "9100", "dpi": "203", "ask_status": "on"}), 0)
	}
	id, err := c.PathID()
	if err != nil {
		return err
	}
	p, err := h.svc.PrinterByID(id)
	if err != nil {
		return err
	}
	return h.printerPage(c, web.NewForm(map[string]string{"code": p.Code, "name": p.Name, "area": p.Area, "mode": p.Mode, "host": p.Host, "port": whole(p.Port),
		"dpi": whole(p.DPI), "ask_status": web.Checked(p.AskStatus), "active": web.Checked(p.Active)}), id)
}

func (h *handler) printerPage(c *web.Ctx, f *web.Form, id int64) error {
	d := formData{F: f, Title: "Add printer", ID: id, A: modeOptions, B: dpiOptions}
	if id != 0 {
		d.Title = "Change printer"
	}
	if !f.OK() {
		return c.RenderInvalid("printer_form", d.Title, d)
	}
	return c.Render("printer_form", d.Title, d)
}

func optionalID(c *web.Ctx) (int64, error) {
	if c.R.PathValue("id") == "" {
		return 0, nil
	}
	return c.PathID()
}

func (h *handler) printerSave(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	v := domain.Printer{Code: f.Text("code", "Code", 20, true), Name: f.Text("name", "Name", 60, false), Area: f.Text("area", "Area", 60, false),
		Mode: f.Choice("mode", "Way to print", modeOptions, true), Host: f.Text("host", "Address", 100, false), Port: int(f.Int("port", "Port", 1, 65535, false)),
		AskStatus: f.Bool("ask_status"), Active: f.Bool("active")}
	v.DPI, _ = strconv.Atoi(f.Choice("dpi", "Resolution", dpiOptions, true))
	v.ID = id
	if f.OK() {
		_, err := h.svc.SavePrinter(c.Actor(), v)
		if err == nil {
			return c.Redirect("/printers", "ok", "Printer saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return h.printerPage(c, f, id)
}

func (h *handler) printerMedia(c *web.Ctx) error {
	f := c.Form()
	m := f.ID("media_id", "Label stock", false)
	if !f.OK() {
		return formFault(f)
	}
	return act(c, func(id int64) error { return h.svc.LoadMedia(c.Actor(), id, m) }, "/printers#p%d", "Roll recorded.")
}

func (h *handler) printerCheck(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	problem, err := h.svc.CheckPrinter(id)
	if err != nil {
		return err
	}
	if problem != "" {
		return c.Redirect("/printers", "error", problem)
	}
	return c.Redirect("/printers", "ok", "The printer answers and is ready.")
}

func (h *handler) mediaForm(c *web.Ctx) error {
	if c.R.PathValue("id") == "" {
		return h.mediaPage(c, web.NewForm(nil), 0)
	}
	id, err := c.PathID()
	if err != nil {
		return err
	}
	m, err := h.svc.MediaByID(id)
	if err != nil {
		return err
	}
	return h.mediaPage(c, web.NewForm(map[string]string{"code": m.Code, "name": m.Name, "material": m.Material, "width_mm": number(m.WidthMM),
		"height_mm": number(m.HeightMM), "active": web.Checked(m.Active)}), id)
}

func (h *handler) mediaPage(c *web.Ctx, f *web.Form, id int64) error {
	d := formData{F: f, Title: "Add label stock", ID: id}
	if id != 0 {
		d.Title = "Change label stock"
	}
	if !f.OK() {
		return c.RenderInvalid("media_form", d.Title, d)
	}
	return c.Render("media_form", d.Title, d)
}

func (h *handler) mediaSave(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	v := domain.Media{Code: f.Text("code", "Code", 20, true), Name: f.Text("name", "Name", 60, false), Material: f.Text("material", "Material", 80, false),
		WidthMM: f.Float("width_mm", "Width", 10, 220, true), HeightMM: f.Float("height_mm", "Height", 5, 400, true), Active: f.Bool("active")}
	v.ID = id
	if f.OK() {
		_, err := h.svc.SaveMedia(c.Actor(), v)
		if err == nil {
			return c.Redirect("/printers", "ok", "Label stock saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return h.mediaPage(c, f, id)
}

// ---- practice printer

type practiceData struct {
	On      bool
	Address string
	Count   int
	Formats []printer.Received
	F       *web.Form
}

func (h *handler) practice(c *web.Ctx) error {
	d := practiceData{F: web.NewForm(nil)}
	if p := h.svc.Practice(); p != nil {
		var st printer.Status
		st, d.Formats, d.Count = p.Snapshot()
		d.On, d.Address = true, p.Address()
		d.F = web.NewForm(map[string]string{"paper": web.Checked(st.PaperOut), "ribbon": web.Checked(st.RibbonOut), "head": web.Checked(st.HeadOpen), "pause": web.Checked(st.Paused)})
	}
	return c.Render("practice", "Practice printer", d)
}

func (h *handler) practiceSet(c *web.Ctx) error {
	p := h.svc.Practice()
	if p == nil {
		return fault.Invalid("", "The practice printer is off. A label manager can give it a port in the settings.")
	}
	f := c.Form()
	p.Set(printer.Status{PaperOut: f.Bool("paper"), RibbonOut: f.Bool("ribbon"), HeadOpen: f.Bool("head"), Paused: f.Bool("pause")})
	return c.Redirect("/practice", "ok", "The practice printer reports this from now on.")
}

// ---- data fields

var kindOptions = []web.Option{{Value: domain.KindText, Label: "Text"}, {Value: domain.KindNumber, Label: "Number"}, {Value: domain.KindGTIN, Label: "GTIN (check digit is tested)"}, {Value: domain.KindChoice, Label: "One value of a list"}}

func (h *handler) fields(c *web.Ctx) error {
	all, err := h.svc.Fields(false)
	if err != nil {
		return err
	}
	return c.Render("fields", "Data fields", all)
}

func (h *handler) fieldForm(c *web.Ctx) error {
	if c.R.PathValue("id") == "" {
		return h.fieldPage(c, web.NewForm(map[string]string{"kind": domain.KindText, "max": "100"}), 0)
	}
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.FieldByID(id)
	if err != nil {
		return err
	}
	return h.fieldPage(c, web.NewForm(map[string]string{"key": v.Key, "name": v.Name, "kind": v.Kind, "max": whole(v.Max), "required": web.Checked(v.Required),
		"choices": strings.Join(v.Choices, ", "), "active": web.Checked(v.Active)}), id)
}

func (h *handler) fieldPage(c *web.Ctx, f *web.Form, id int64) error {
	d := formData{F: f, Title: "Add data field", ID: id, A: kindOptions}
	if id != 0 {
		d.Title = "Change data field"
	}
	if !f.OK() {
		return c.RenderInvalid("field_form", d.Title, d)
	}
	return c.Render("field_form", d.Title, d)
}

func (h *handler) fieldSave(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	v := domain.Field{Key: f.Text("key", "Key", 20, true), Name: f.Text("name", "Name", 60, true), Kind: f.Choice("kind", "Kind", kindOptions, true),
		Max: int(f.Int("max", "Most characters", 1, 2000, true)), Required: f.Bool("required"), Choices: list(f.Text("choices", "Values", 500, false)), Active: f.Bool("active")}
	v.ID = id
	if f.OK() {
		_, err := h.svc.SaveField(c.Actor(), v)
		if err == nil {
			return c.Redirect("/fields", "ok", "Data field saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return h.fieldPage(c, f, id)
}

// ---- reports and settings

type reportData struct {
	F      *web.Form
	Report domain.Report
	Waste  []web.Point
	Query  string
}

// period reads from and to dates; the default is the last 30 days. The end
// date is included.
func period(c *web.Ctx) (from, to time.Time, f *web.Form) {
	now := time.Now()
	f = web.NewForm(map[string]string{"from": c.Query("from"), "to": c.Query("to")})
	if f.Get("from") == "" {
		f.Values.Set("from", web.FormatDate(now.AddDate(0, 0, -29)))
	}
	if f.Get("to") == "" {
		f.Values.Set("to", web.FormatDate(now))
	}
	from, to = f.Date("from", "From", true), f.Date("to", "To", true)
	if f.OK() && to.Before(from) {
		f.Fail("to", "The end date is before the start date.")
	}
	return from, to.AddDate(0, 0, 1), f
}

func (h *handler) reports(c *web.Ctx) error {
	from, to, f := period(c)
	d := reportData{F: f, Query: url.Values{"from": {f.Get("from")}, "to": {f.Get("to")}}.Encode()}
	if !f.OK() {
		return c.RenderInvalid("reports", "Reports", d)
	}
	var err error
	if d.Report, err = h.svc.Report(from, to); err != nil {
		return err
	}
	for _, r := range d.Report.Templates {
		d.Waste = append(d.Waste, web.Point{Label: r.Name, Value: r.Waste(), Text: fmt.Sprintf("%.1f %% of %d", r.Waste(), r.Issued)})
	}
	return c.Render("reports", "Reports", d)
}

func (h *handler) deliveriesCSV(c *web.Ctx) error {
	from, to, f := period(c)
	if !f.OK() {
		return formFault(f)
	}
	all, err := h.svc.Outputs("", from, to)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(all))
	for _, o := range all {
		kind := "labels"
		if o.Sample {
			kind = "first label"
		}
		rows = append(rows, []string{web.IDString(o.ID), o.Job.Number, o.Job.ItemCode, o.Job.Template.Code, fmt.Sprint(o.Job.Version.No), o.Printer.Code, kind,
			fmt.Sprint(o.From), fmt.Sprint(o.To()), fmt.Sprint(o.CameOut), o.Status, web.FormatDateTime(o.CreatedAt), o.By, o.Problem})
	}
	return c.CSV("label-deliveries.csv", []string{"Delivery", "Job", "Item", "Template", "Version", "Printer", "Kind", "From", "To", "Came out", "Status", "Time", "By", "Problem"}, rows)
}

func (h *handler) settings(c *web.Ctx) error {
	s, err := h.svc.Settings()
	if err != nil {
		return err
	}
	return c.Render("settings", "Settings", web.NewForm(map[string]string{"four_eyes": web.Checked(s.FourEyes), "diff_pct": web.FormatFloat(s.DiffPct),
		"max_labels": whole(s.MaxLabels), "min_module": web.FormatFloat(s.MinModule), "min_bar": web.FormatFloat(s.MinBar), "practice_port": whole(s.PracticePort)}))
}

func (h *handler) settingsSave(c *web.Ctx) error {
	f := c.Form()
	v := domain.Settings{FourEyes: f.Bool("four_eyes"), DiffPct: f.Float("diff_pct", "Difference", 0, 100, true), MaxLabels: int(f.Int("max_labels", "Most labels", 1, 100000, true)),
		MinModule: f.Float("min_module", "Narrowest bar", 0, 2, true), MinBar: f.Float("min_bar", "Bar height", 0, 200, true),
		PracticePort: int(f.Int("practice_port", "Practice printer port", 1024, 65535, false))}
	if f.OK() {
		err := h.svc.SaveSettings(c.Actor(), v)
		if err == nil {
			return c.Redirect("/settings", "ok", "Settings saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("settings", "Settings", f)
}
