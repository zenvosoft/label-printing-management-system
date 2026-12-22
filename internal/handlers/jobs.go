package handlers

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"zenvosoft.com/label-printing-management-system/internal/domain"
	"zenvosoft.com/label-printing-management-system/internal/platform/web"
)

const jobPage = "/jobs/%d"

var jobStates = []web.Option{
	{Value: "open", Label: "Open"}, {Value: domain.Requested, Label: "Reprint requested"}, {Value: domain.Prepared, Label: "Prepared"}, {Value: domain.Released, Label: "Released"},
	{Value: domain.Closed, Label: "Closed"}, {Value: domain.Cancelled, Label: "Cancelled"}, {Value: domain.Refused, Label: "Refused"},
}

type jobsData struct {
	F      *web.Form
	Jobs   []domain.JobRow
	Pager  web.Pager
	States []web.Option
	Export string
}

func jobFilter(c *web.Ctx) (domain.JobFilter, *web.Form) {
	f := web.NewForm(map[string]string{"q": c.Query("q"), "status": c.Query("status"), "from": c.Query("from"), "to": c.Query("to")})
	v := domain.JobFilter{Search: f.Get("q"), Status: f.Choice("status", "Status", jobStates, false), From: f.Date("from", "From", false), To: f.Date("to", "To", false)}
	if !v.To.IsZero() {
		v.To = v.To.AddDate(0, 0, 1)
	}
	return v, f
}

func (h *handler) jobs(c *web.Ctx) error {
	v, f := jobFilter(c)
	d := jobsData{F: f, States: jobStates, Export: "/jobs.csv?" + url.Values{"q": {f.Get("q")}, "status": {f.Get("status")}, "from": {f.Get("from")}, "to": {f.Get("to")}}.Encode()}
	if !f.OK() {
		return c.RenderInvalid("jobs", "Print jobs", d)
	}
	all, err := h.svc.Jobs(v)
	if err != nil {
		return err
	}
	d.Jobs, d.Pager = web.Paginate(c, all, 25)
	return c.Render("jobs", "Print jobs", d)
}

func (h *handler) jobsCSV(c *web.Ctx) error {
	v, f := jobFilter(c)
	if !f.OK() {
		return formFault(f)
	}
	all, err := h.svc.Jobs(v)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(all))
	for _, j := range all {
		values := make([]string, 0, len(j.Values))
		for k, x := range j.Values {
			values = append(values, k+"="+x)
		}
		slices.Sort(values)
		diff := ""
		if j.Status == domain.Closed {
			diff = fmt.Sprint(j.Difference())
		}
		rows = append(rows, []string{j.Number, j.Status, j.Order, j.ItemCode, fmt.Sprint(j.ItemRev), j.Template.Code, fmt.Sprint(j.Version.No), j.Printer.Code, fmt.Sprint(j.Quantity),
			fmt.Sprint(j.Printed), fmt.Sprint(j.Samples), fmt.Sprint(j.Used), fmt.Sprint(j.Destroyed), fmt.Sprint(j.Kept), diff, strings.Join(values, " "), j.By, j.ReleasedBy, web.FormatDateTime(j.CreatedAt), web.FormatDateTime(j.ClosedAt), j.Reason, j.Note})
	}
	return c.CSV("label-jobs.csv", []string{"Job", "Status", "Order", "Item", "Data revision", "Template", "Version", "Printer", "Quantity", "Printed", "First labels", "Used", "Destroyed", "Kept", "Difference", "Values", "Prepared by", "Released by", "Created", "Closed", "Reprint reason", "Note"}, rows)
}

type jobChoice struct {
	Q    string
	Rows []jobPair
}

type jobPair struct {
	Item     domain.Item
	Template domain.TemplateRow
}

type jobInput struct {
	domain.Input
	Options []web.Option
}

type jobFormData struct {
	F        *web.Form
	Item     domain.Item
	Template domain.TemplateRow
	Printers []web.Option
	Inputs   []jobInput
	Preview  domain.Preview
	Dates    bool
}

// jobForm first shows which labels exist for an item, then asks for the
// values of the chosen one.
func (h *handler) jobForm(c *web.Ctx) error {
	item, template := queryInt(c, "item"), queryInt(c, "template")
	if item == 0 || template == 0 {
		return h.jobChoice(c)
	}
	return h.jobPageForm(c, web.NewForm(map[string]string{"base": web.FormatDate(time.Now())}), item, template)
}

func (h *handler) jobChoice(c *web.Ctx) error {
	d := jobChoice{Q: c.Query("q")}
	items, err := h.svc.Items(d.Q, "")
	if err != nil {
		return err
	}
	templates, err := h.svc.Templates("", false)
	if err != nil {
		return err
	}
	for _, i := range items {
		for _, t := range templates {
			if i.Revision > 0 && t.Current.ID != 0 && slices.Contains(i.Templates, t.ID) {
				d.Rows = append(d.Rows, jobPair{i, t})
			}
		}
		if len(d.Rows) >= 100 {
			break
		}
	}
	return c.Render("job_choose", "Prepare a print job", d)
}

func (h *handler) jobPageForm(c *web.Ctx, f *web.Form, itemID, templateID int64) error {
	item, err := h.svc.Item(itemID)
	if err != nil {
		return err
	}
	t, err := h.svc.Template(templateID)
	if err != nil {
		return err
	}
	d := jobFormData{F: f, Item: item.Item, Template: t.TemplateRow}
	for _, in := range t.Current.Inputs {
		if in.Source == domain.Date {
			d.Dates = true
		}
		d.Inputs = append(d.Inputs, jobInput{in, choices(in.Choices)})
	}
	for _, p := range item.Labels {
		if p.Template.ID == templateID {
			d.Preview = p
		}
	}
	all, err := h.svc.Printers(true)
	if err != nil {
		return err
	}
	for _, p := range all {
		name := p.Label()
		if p.MediaID != t.MediaID {
			name += " (needs another roll)"
		}
		d.Printers = append(d.Printers, web.Option{Value: web.IDString(p.ID), Label: name})
		if p.MediaID == t.MediaID && f.Get("printer_id") == "" {
			f.Values.Set("printer_id", web.IDString(p.ID))
		}
	}
	if !f.OK() {
		return c.RenderInvalid("job_form", "Prepare a print job", d)
	}
	return c.Render("job_form", "Prepare a print job", d)
}

func (h *handler) jobSave(c *web.Ctx) error {
	f := c.Form()
	item, template := f.ID("item_id", "Item", true), f.ID("template_id", "Template", true)
	v := domain.Job{ItemID: item, TemplateID: template, PrinterID: f.ID("printer_id", "Printer", true), Order: f.Text("order", "Order", 40, false),
		Quantity: int(f.Int("quantity", "Labels", 1, 100000, true)), Base: f.Date("base", "Base date", true), Values: map[string]string{}}
	for name := range f.Values {
		if key, ok := strings.CutPrefix(name, "v_"); ok {
			v.Values[key] = f.Get(name)
		}
	}
	if f.OK() {
		id, err := h.svc.CreateJob(actor(c), v)
		if err == nil {
			return c.Redirect(fmt.Sprintf(jobPage, id), "ok", "Job prepared. Print the first label next.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	if item == 0 || template == 0 {
		return formFault(f)
	}
	return h.jobPageForm(c, f, item, template)
}

func (h *handler) job(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.Job(id, int(queryInt(c, "label")))
	if err != nil {
		return err
	}
	all, err := h.svc.Printers(true)
	if err != nil {
		return err
	}
	return c.Render("job", "Job "+v.Number, struct {
		domain.JobView
		All []domain.PrinterRow
	}{v, all})
}

// delivered goes on after a delivery: to the labels when a person has to
// print or collect them, and back to the job otherwise.
func delivered(c *web.Ctx, o domain.Output, message string) error {
	if o.Status == domain.OutOpen {
		return c.Redirect(fmt.Sprintf("/outputs/%d", o.ID), "ok", "The labels are ready. Print them, then say how many came out.")
	}
	return c.Redirect(fmt.Sprintf(jobPage, o.JobID), "ok", message)
}

func (h *handler) jobSample(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	o, err := h.svc.Print(actor(c), id, true, 1)
	if err != nil {
		return err
	}
	return delivered(c, o, "First label sent. Compare it with the job.")
}

func (h *handler) jobPrint(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	n := f.Int("count", "Labels", 1, 100000, true)
	if !f.OK() {
		return formFault(f)
	}
	o, err := h.svc.Print(actor(c), id, false, int(n))
	if err != nil {
		return err
	}
	return delivered(c, o, fmt.Sprintf("Labels %d to %d were sent to the printer.", o.From, o.To()))
}

func (h *handler) jobRelease(c *web.Ctx) error {
	scan, err := text(c, "scan", "Scan", false)
	if err != nil {
		return err
	}
	return act(c, func(id int64) error { return h.svc.Release(actor(c), id, scan) }, jobPage, "First label released. The job can be printed.")
}

func (h *handler) jobClose(c *web.Ctx) error {
	f := c.Form()
	used, destroyed, kept := f.Int("used", "Used", 0, 1e6, true), f.Int("destroyed", "Destroyed", 0, 1e6, true), f.Int("kept", "Kept", 0, 1e6, true)
	note := f.Text("note", "Explanation", 300, false)
	if !f.OK() {
		return formFault(f)
	}
	return act(c, func(id int64) error {
		return h.svc.Close(actor(c), id, int(used), int(destroyed), int(kept), note)
	}, jobPage, "Job closed.")
}

func (h *handler) jobCancel(c *web.Ctx) error {
	reason, err := text(c, "reason", "Reason", true)
	if err != nil {
		return err
	}
	return act(c, func(id int64) error { return h.svc.CancelJob(actor(c), id, reason) }, jobPage, "Job cancelled.")
}

func (h *handler) jobReprint(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	from, to := f.Int("from", "From", 1, 1e6, true), f.Int("to", "To", 1, 1e6, true)
	printer, reason := f.ID("printer_id", "Printer", true), f.Text("reason", "Reason", 200, true)
	if !f.OK() {
		return formFault(f)
	}
	n, err := h.svc.Reprint(actor(c), id, int(from), int(to), printer, reason)
	if err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf(jobPage, n), "ok", "Reprint requested. A label manager has to allow it.")
}

func (h *handler) jobAllow(c *web.Ctx) error {
	return act(c, func(id int64) error { return h.svc.DecideReprint(actor(c), id, true, "") }, jobPage, "Reprint allowed.")
}

func (h *handler) jobRefuse(c *web.Ctx) error {
	remark, err := text(c, "remark", "Reason", true)
	if err != nil {
		return err
	}
	return act(c, func(id int64) error { return h.svc.DecideReprint(actor(c), id, false, remark) }, jobPage, "Reprint refused.")
}

func (h *handler) sheet(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.Sheet(id)
	if err != nil {
		return err
	}
	return c.Render("sheet", fmt.Sprintf("Labels of %s", v.Job.Number), v)
}

func (h *handler) sheetFile(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	body, err := h.svc.OutputZPL(id)
	if err != nil {
		return err
	}
	return file(c, fmt.Sprintf("labels-%d.zpl", id), body)
}

func (h *handler) confirm(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	n := f.Int("came_out", "Labels that came out", 0, 1e6, true)
	if !f.OK() {
		return formFault(f)
	}
	job, err := h.svc.Confirm(actor(c), id, int(n))
	if err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf(jobPage, job), "ok", "Saved.")
}
