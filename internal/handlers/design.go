package handlers

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"zenvosoft.com/label-printing-management-system/internal/domain"
	"zenvosoft.com/label-printing-management-system/internal/label"
	"zenvosoft.com/label-printing-management-system/internal/platform/fault"
	"zenvosoft.com/label-printing-management-system/internal/platform/store"
	"zenvosoft.com/label-printing-management-system/internal/platform/web"
)

// ---- items

type itemsData struct {
	Q, State string
	Items    []domain.Item
	Pager    web.Pager
}

func (h *handler) items(c *web.Ctx) error {
	d := itemsData{Q: c.Query("q"), State: c.Query("state")}
	all, err := h.svc.Items(d.Q, d.State)
	if err != nil {
		return err
	}
	d.Items, d.Pager = web.Paginate(c, all, 25)
	return c.Render("items", "Items", d)
}

func (h *handler) item(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.Item(id)
	if err != nil {
		return err
	}
	return c.Render("item", v.Code, v)
}

type itemForm struct {
	F      *web.Form
	Title  string
	ID     int64
	New    bool // no data was approved yet
	Fields []itemField
}

type itemField struct {
	domain.Field
	Options []web.Option
}

func (h *handler) itemForm(c *web.Ctx) error {
	if c.R.PathValue("id") == "" {
		return h.itemPage(c, web.NewForm(nil), domain.Item{})
	}
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.Item(id)
	if err != nil {
		return err
	}
	// An open proposal is changed further; otherwise the approved data is the start.
	name, values := v.Name, v.Values
	if v.Waiting {
		name, values = v.NewName, v.NewValues
	}
	f := web.NewForm(map[string]string{"code": v.Code, "name": name, "reason": v.Reason})
	for k, x := range values {
		f.Values.Set("v_"+k, x)
	}
	return h.itemPage(c, f, v.Item)
}

func (h *handler) itemPage(c *web.Ctx, f *web.Form, v domain.Item) error {
	d := itemForm{F: f, Title: "Propose a new item", ID: v.ID, New: v.Revision == 0}
	if v.ID != 0 {
		d.Title = "Propose data for " + v.Code
	}
	all, err := h.svc.Fields(true)
	if err != nil {
		return err
	}
	for _, x := range all {
		d.Fields = append(d.Fields, itemField{x, choices(x.Choices)})
	}
	if !f.OK() {
		return c.RenderInvalid("item_form", d.Title, d)
	}
	return c.Render("item_form", d.Title, d)
}

func choices(values []string) []web.Option {
	var out []web.Option
	for _, v := range values {
		out = append(out, web.Option{Value: v, Label: v})
	}
	return out
}

func (h *handler) itemSave(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	var old domain.Item
	if id != 0 {
		v, err := h.svc.Item(id)
		if err != nil {
			return err
		}
		old = v.Item
	}
	f := c.Form()
	code := old.Code
	if id == 0 {
		code = f.Text("code", "Code", 30, true)
	}
	name, reason := f.Text("name", "Name", 100, true), f.Text("reason", "Reason", 200, false)
	all, err := h.svc.Fields(true)
	if err != nil {
		return err
	}
	values := map[string]string{}
	for _, x := range all {
		values[x.Key] = f.Get("v_" + x.Key)
	}
	if f.OK() {
		id, err := h.svc.Propose(c.Actor(), id, code, name, reason, values)
		if err == nil {
			return c.Redirect(fmt.Sprintf("/items/%d", id), "ok", "Proposal saved. A label manager has to approve it.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return h.itemPage(c, f, old)
}

type importData struct {
	F      *web.Form
	Fields []domain.Field
}

func (h *handler) importPage(c *web.Ctx, f *web.Form) error {
	all, err := h.svc.Fields(true)
	if err != nil {
		return err
	}
	if !f.OK() {
		return c.RenderInvalid("item_import", "Import item data", importData{f, all})
	}
	return c.Render("item_import", "Import item data", importData{f, all})
}

func (h *handler) itemImportForm(c *web.Ctx) error { return h.importPage(c, web.NewForm(nil)) }

func (h *handler) itemImport(c *web.Ctx) error {
	f := c.Form()
	text, reason := f.Get("text"), f.Text("reason", "Reason", 200, true)
	if text == "" {
		raw, err := c.Upload("file")
		if err != nil {
			f.Fail("text", "Choose a file or paste the list.")
		}
		text = string(raw)
	}
	if f.OK() {
		n, same, err := h.svc.ImportItems(c.Actor(), text, reason)
		if err == nil {
			return c.Redirect("/items?state=waiting", "ok", fmt.Sprintf("Proposals: %d. Without a difference: %d.", n, same))
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return h.importPage(c, f)
}

func (h *handler) itemApprove(c *web.Ctx) error {
	return act(c, func(id int64) error { return h.svc.DecideItem(c.Actor(), id, true, "") }, "/items/%d", "Data approved. New jobs use it from now on.")
}

func (h *handler) itemDrop(c *web.Ctx) error {
	remark, err := text(c, "remark", "Reason", true)
	if err != nil {
		return err
	}
	return act(c, func(id int64) error { return h.svc.DecideItem(c.Actor(), id, false, remark) }, "/items/%d", "Proposal dropped.")
}

func (h *handler) itemActive(c *web.Ctx) error {
	on := c.Form().Get("active") == "on"
	return act(c, func(id int64) error { return h.svc.SetItemActive(c.Actor(), id, on) }, "/items/%d", "Saved.")
}

func (h *handler) itemTemplate(c *web.Ctx) error {
	f := c.Form()
	t := f.ID("template_id", "Template", true)
	if !f.OK() {
		return formFault(f)
	}
	return act(c, func(id int64) error { return h.svc.Assign(c.Actor(), id, t, f.Get("remove") == "") }, "/items/%d", "Saved.")
}

// ---- templates

type templatesData struct {
	Q         string
	All       bool
	Templates []domain.TemplateRow
	Pager     web.Pager
}

func (h *handler) templates(c *web.Ctx) error {
	d := templatesData{Q: c.Query("q"), All: c.Query("all") == "on"}
	all, err := h.svc.Templates(d.Q, d.All)
	if err != nil {
		return err
	}
	d.Templates, d.Pager = web.Paginate(c, all, 25)
	return c.Render("templates", "Templates", d)
}

func (h *handler) template(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.Template(id)
	if err != nil {
		return err
	}
	return c.Render("template", v.Label(), v)
}

func (h *handler) templateForm(c *web.Ctx) error {
	if c.R.PathValue("id") == "" {
		return h.templatePage(c, web.NewForm(nil), 0)
	}
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.Template(id)
	if err != nil {
		return err
	}
	return h.templatePage(c, web.NewForm(map[string]string{"code": v.Code, "name": v.Name, "use": v.Use, "media_id": web.IDString(v.MediaID), "active": web.Checked(v.Active)}), id)
}

func (h *handler) templatePage(c *web.Ctx, f *web.Form, id int64) error {
	m, err := h.svc.MediaList(false)
	if err != nil {
		return err
	}
	d := formData{F: f, Title: "Add template", ID: id, A: mediaOptions(m)}
	if id != 0 {
		d.Title = "Change template"
	}
	if !f.OK() {
		return c.RenderInvalid("template_form", d.Title, d)
	}
	return c.Render("template_form", d.Title, d)
}

func (h *handler) templateSave(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	v := domain.Template{Code: f.Text("code", "Code", 30, true), Name: f.Text("name", "Name", 80, true), Use: f.Text("use", "Where the label goes", 80, false),
		MediaID: f.ID("media_id", "Label stock", true), Active: f.Bool("active")}
	v.ID = id
	if f.OK() {
		id, err := h.svc.SaveTemplate(c.Actor(), v)
		if err == nil {
			return c.Redirect(fmt.Sprintf("/templates/%d", id), "ok", "Template saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return h.templatePage(c, f, id)
}

func (h *handler) versionNew(c *web.Ctx) error {
	change, err := text(c, "change", "What changes", true)
	if err != nil {
		return err
	}
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.NewVersion(c.Actor(), id, change)
	if err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/versions/%d", v), "ok", "The new version is a copy of the version in use.")
}

func (h *handler) counter(c *web.Ctx) error {
	f := c.Form()
	name, next := f.Text("name", "Counter", 20, true), f.Int("next", "Next number", 1, 1e15, true)
	if !f.OK() {
		return formFault(f)
	}
	return act(c, func(id int64) error { return h.svc.SetCounter(c.Actor(), id, name, next) }, "/templates/%d", "Counter raised.")
}

type versionData struct {
	domain.VersionView
	ItemID int64
	DPI    string
	DPIs   []web.Option
	Items  []web.Option
	F      *web.Form
}

// Place is the position of a variable as people count.
func (versionData) Place(index int) int { return index + 1 }

func (h *handler) version(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"item": c.Query("item"), "dpi": c.Query("dpi")})
	dpi, _ := strconv.Atoi(f.Choice("dpi", "Resolution", dpiOptions, false))
	if dpi == 0 {
		dpi = 203
		f = web.NewForm(map[string]string{"item": c.Query("item"), "dpi": "203"})
	}
	v, err := h.svc.Version(id, queryInt(c, "item"), dpi)
	if err != nil {
		return err
	}
	d := versionData{VersionView: v, F: f, DPIs: dpiOptions}
	for _, i := range v.Used {
		d.Items = append(d.Items, web.Option{Value: web.IDString(i.ID), Label: i.Label()})
	}
	return c.Render("version", fmt.Sprintf("%s v%d", v.Template.Code, v.No), d)
}

// versionZPL gives the example label as ZPL, to try it on a printer.
func (h *handler) versionZPL(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.Version(id, queryInt(c, "item"), 203)
	if err != nil {
		return err
	}
	if v.Preview.Problem != "" {
		return fault.Invalid("", "%s", v.Preview.Problem)
	}
	return file(c, fmt.Sprintf("example-%d.zpl", id), v.Preview.Drawing.ZPL(1))
}

func file(c *web.Ctx, name, body string) error {
	c.W.Header().Set("Content-Type", "text/plain; charset=utf-8")
	c.W.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	c.W.WriteHeader(http.StatusOK)
	_, err := c.W.Write([]byte(body))
	return err
}

func (h *handler) versionSubmit(c *web.Ctx) error {
	return act(c, func(id int64) error { return h.svc.Submit(c.Actor(), id) }, "/versions/%d", "Submitted. Another label manager has to approve it.")
}

func (h *handler) versionApprove(c *web.Ctx) error {
	return act(c, func(id int64) error { return h.svc.Decide(c.Actor(), id, true, "") }, "/versions/%d", "Approved. New jobs use this version.")
}

func (h *handler) versionReturn(c *web.Ctx) error {
	remark, err := text(c, "remark", "Remark", true)
	if err != nil {
		return err
	}
	return act(c, func(id int64) error { return h.svc.Decide(c.Actor(), id, false, remark) }, "/versions/%d", "Returned as a draft.")
}

func (h *handler) versionWithdraw(c *web.Ctx) error {
	reason, err := text(c, "reason", "Reason", true)
	if err != nil {
		return err
	}
	return act(c, func(id int64) error { return h.svc.Withdraw(c.Actor(), id, reason) }, "/versions/%d", "Withdrawn. Nothing can be printed with it any more.")
}

// ---- elements and variables of a draft

var (
	elementKinds = []web.Option{{Value: label.Text, Label: "Text"}, {Value: label.GS1128, Label: "GS1-128 barcode"}, {Value: label.Code128, Label: "Code 128 barcode"}, {Value: label.EAN13, Label: "EAN-13 barcode"}, {Value: label.Box, Label: "Line, frame or filled box"}}
	alignOptions = []web.Option{{Value: "L", Label: "Left"}, {Value: "C", Label: "Centre"}, {Value: "R", Label: "Right"}}
	sources      = []web.Option{{Value: domain.Ask, Label: "Typed for each job"}, {Value: domain.Choice, Label: "Chosen from a list for each job"}, {Value: domain.AskDate, Label: "Date typed for each job"}, {Value: domain.Date, Label: "Date calculated from the base date"}, {Value: domain.Counter, Label: "Counter, a new number for each label"}}
)

type elementData struct {
	domain.VersionView
	F        *web.Form
	Edit     int // number of the element, 0 for a new one
	Kinds    []web.Option
	Aligns   []web.Option
	Defaults bool
}

// number of an element or position of a variable in the path; 0 for new.
func pathNo(c *web.Ctx) (int, error) {
	s := c.R.PathValue("no")
	if s == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 {
		return 0, store.ErrNotFound
	}
	return n, nil
}

func (h *handler) draftPage(c *web.Ctx) (domain.VersionView, int, error) {
	id, err := c.PathID()
	if err != nil {
		return domain.VersionView{}, 0, err
	}
	no, err := pathNo(c)
	if err != nil {
		return domain.VersionView{}, 0, err
	}
	v, err := h.svc.Version(id, 0, 203)
	if err == nil && v.Status != domain.Draft {
		err = fault.Invalid("", "Only a draft can be changed.")
	}
	return v, no, err
}

func (h *handler) elementForm(c *web.Ctx) error {
	v, no, err := h.draftPage(c)
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"kind": c.Query("kind"), "x": "3", "y": "3", "w": "60", "h": "12", "size": "3", "lines": "1", "align": "L", "module": "0.25", "thick": "0.3", "readable": "on"})
	if no > 0 {
		i := slices.IndexFunc(v.Elements, func(e domain.Element) bool { return e.No == no })
		if i < 0 {
			return store.ErrNotFound
		}
		e := v.Elements[i]
		f = web.NewForm(map[string]string{"kind": e.Kind, "x": web.FormatFloat(e.X), "y": web.FormatFloat(e.Y), "w": number(e.W), "h": number(e.H), "size": number(e.Size),
			"lines": whole(e.Lines), "align": e.Align, "module": number(e.Module), "thick": web.FormatFloat(e.Thick), "readable": web.Checked(e.Readable), "content": e.Content})
	}
	return h.elementPage(c, v, no, f)
}

func (h *handler) elementPage(c *web.Ctx, v domain.VersionView, no int, f *web.Form) error {
	d := elementData{VersionView: v, F: f, Edit: no, Kinds: elementKinds, Aligns: alignOptions}
	title := "Add element"
	if no > 0 {
		title = fmt.Sprintf("Element %d", no)
	}
	if !f.OK() {
		return c.RenderInvalid("element_form", title, d)
	}
	return c.Render("element_form", title, d)
}

func (h *handler) elementSave(c *web.Ctx) error {
	v, no, err := h.draftPage(c)
	if err != nil {
		return err
	}
	f := c.Form()
	e := domain.Element{No: no, Kind: f.Choice("kind", "Kind", elementKinds, true), X: f.Float("x", "From the left", 0, 500, true), Y: f.Float("y", "From the top", 0, 500, true),
		W: f.Float("w", "Width", 0, 500, false), H: f.Float("h", "Height", 0, 500, false), Size: f.Float("size", "Letter height", 0, 100, false), Lines: int(f.Int("lines", "Lines", 1, 40, false)),
		Align: f.Choice("align", "Align", alignOptions, false), Module: f.Float("module", "Narrowest bar", 0, 2, false), Thick: f.Float("thick", "Line", 0, 50, false),
		Readable: f.Bool("readable"), Content: f.Text("content", "Content", 1000, false)}
	if e.Align == "" {
		e.Align = "L"
	}
	if f.OK() {
		err := h.svc.SaveElement(c.Actor(), v.Version.ID, e)
		if err == nil {
			return c.Redirect(fmt.Sprintf("/versions/%d", v.Version.ID), "ok", "Element saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return h.elementPage(c, v, no, f)
}

func (h *handler) elementDelete(c *web.Ctx) error {
	no, err := pathNo(c)
	if err != nil {
		return err
	}
	return act(c, func(id int64) error { return h.svc.DeleteElement(c.Actor(), id, no) }, "/versions/%d", "Element removed.")
}

type inputData struct {
	domain.VersionView
	F       *web.Form
	Edit    int
	Sources []web.Option
}

func (h *handler) inputForm(c *web.Ctx) error {
	v, no, err := h.draftPage(c)
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"min": "1", "max": "20", "format": "DD.MM.YYYY", "width": "6"})
	if no > 0 {
		if no > len(v.Inputs) {
			return store.ErrNotFound
		}
		in := v.Inputs[no-1]
		join := ""
		for i, x := range in.Choices {
			if i > 0 {
				join += ", "
			}
			join += x
		}
		f = web.NewForm(map[string]string{"name": in.Name, "label": in.Label, "source": in.Source, "digits": web.Checked(in.Digits), "min": fmt.Sprint(in.Min), "max": whole(in.Max),
			"choices": join, "months": fmt.Sprint(in.Months), "days": fmt.Sprint(in.Days), "end_of_month": web.Checked(in.EndOfMonth), "format": in.Format, "prefix": in.Prefix, "width": whole(in.Width)})
	}
	return h.inputPage(c, v, no, f)
}

func (h *handler) inputPage(c *web.Ctx, v domain.VersionView, no int, f *web.Form) error {
	d := inputData{v, f, no, sources}
	title := "Add variable"
	if no > 0 {
		title = "Change variable"
	}
	if !f.OK() {
		return c.RenderInvalid("variable_form", title, d)
	}
	return c.Render("variable_form", title, d)
}

func (h *handler) inputSave(c *web.Ctx) error {
	v, no, err := h.draftPage(c)
	if err != nil {
		return err
	}
	if no > len(v.Inputs) {
		return store.ErrNotFound
	}
	old := ""
	if no > 0 {
		old = v.Inputs[no-1].Name
	}
	f := c.Form()
	in := domain.Input{Name: f.Text("name", "Name", 20, true), Label: f.Text("label", "Question", 60, true), Source: f.Choice("source", "Where the value comes from", sources, true),
		Digits: f.Bool("digits"), Min: int(f.Int("min", "Fewest characters", 0, 200, false)), Max: int(f.Int("max", "Most characters", 1, 200, false)), Choices: list(f.Text("choices", "Values", 500, false)),
		Months: int(f.Int("months", "Months", -240, 240, false)), Days: int(f.Int("days", "Days", -5000, 5000, false)), EndOfMonth: f.Bool("end_of_month"),
		Format: f.Text("format", "Date format", 20, false), Prefix: f.Text("prefix", "Prefix", 20, false), Width: int(f.Int("width", "Digits", 1, 15, false))}
	if f.OK() {
		err := h.svc.SaveInput(c.Actor(), v.Version.ID, old, in)
		if err == nil {
			return c.Redirect(fmt.Sprintf("/versions/%d", v.Version.ID), "ok", "Variable saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return h.inputPage(c, v, no, f)
}

func (h *handler) inputDelete(c *web.Ctx) error {
	v, no, err := h.draftPage(c)
	if err != nil {
		return err
	}
	if no < 1 || no > len(v.Inputs) {
		return store.ErrNotFound
	}
	return act(c, func(id int64) error { return h.svc.DeleteInput(c.Actor(), id, v.Inputs[no-1].Name) }, "/versions/%d", "Variable removed.")
}
