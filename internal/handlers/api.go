package handlers

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"zenvosoft.com/label-printing-management-system/internal/domain"
	"zenvosoft.com/label-printing-management-system/internal/platform/auth"
	"zenvosoft.com/label-printing-management-system/internal/platform/fault"
	"zenvosoft.com/label-printing-management-system/internal/platform/web"
)

func (h *handler) registerAPI(app *web.App) {
	app.API("GET /api/v1/items/{code}", auth.Viewer, h.apiItem)
	app.API("PUT /api/v1/items/{code}", auth.Operator, h.apiPropose)
	app.API("POST /api/v1/jobs", auth.Operator, h.apiJobCreate)
	app.API("GET /api/v1/jobs/{number}", auth.Viewer, h.apiJob)
	app.API("GET /api/v1/deliveries", auth.Viewer, h.apiDeliveries)
	app.API("GET /api/v1/deliveries/{id}/zpl", auth.Operator, h.apiZPL)
	app.API("POST /api/v1/deliveries/{id}/confirm", auth.Operator, h.apiConfirm)
}

func (h *handler) itemByCode(code string) (domain.Item, bool, error) {
	for _, state := range []string{"", "inactive"} {
		all, err := h.svc.Items("", state)
		if err != nil {
			return domain.Item{}, false, err
		}
		for _, i := range all {
			if strings.EqualFold(i.Code, strings.TrimSpace(code)) {
				return i, true, nil
			}
		}
	}
	return domain.Item{}, false, nil
}

func missing(c *web.Ctx, format string, args ...any) error {
	return c.JSON(http.StatusNotFound, map[string]string{"error": fmt.Sprintf(format, args...)})
}

func itemJSON(i domain.Item) map[string]any {
	out := map[string]any{"code": i.Code, "active": i.Active, "revision": i.Revision, "name": i.Name, "values": i.Values, "proposal_waiting": i.Waiting}
	if i.Values == nil {
		out["values"] = map[string]string{}
	}
	return out
}

func (h *handler) apiItem(c *web.Ctx) error {
	i, ok, err := h.itemByCode(c.R.PathValue("code"))
	if err != nil {
		return err
	}
	if !ok {
		return missing(c, "There is no item %s.", c.R.PathValue("code"))
	}
	return c.JSON(http.StatusOK, itemJSON(i))
}

// apiPropose lets an ERP system hand over data. It changes nothing on labels
// until a person approves it. Values that are not sent keep their content.
func (h *handler) apiPropose(c *web.Ctx) error {
	var in struct {
		Name   string            `json:"name"`
		Reason string            `json:"reason"`
		Values map[string]string `json:"values"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	code := strings.TrimSpace(c.R.PathValue("code"))
	i, _, err := h.itemByCode(code)
	if err != nil {
		return err
	}
	fields, err := h.svc.Fields(true)
	if err != nil {
		return err
	}
	values := map[string]string{}
	for _, f := range fields {
		values[f.Key] = i.Values[f.Key]
		if v, sent := in.Values[f.Key]; sent {
			values[f.Key] = v
			delete(in.Values, f.Key)
		}
	}
	for k := range in.Values {
		return fault.Invalid(k, "There is no data field %q.", k)
	}
	if in.Name == "" {
		in.Name = i.Name
	}
	if in.Name == "" || len([]rune(in.Name)) > 100 || len([]rune(code)) > 30 || len([]rune(in.Reason)) > 200 {
		return fault.Invalid("name", "Give a name of 1 to 100 characters, a code of at most 30 and a reason of at most 200.")
	}
	id, err := h.svc.Propose(c.Actor(), i.ID, code, in.Name, in.Reason, values)
	if err != nil {
		return err
	}
	v, err := h.svc.Item(id)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusAccepted, itemJSON(v.Item))
}

func jobJSON(v domain.JobView) map[string]any {
	out := map[string]any{"number": v.Number, "status": v.Status, "item": v.ItemCode, "item_revision": v.ItemRev, "template": v.Template.Code, "version": v.Version.No,
		"printer": v.Printer.Code, "order": v.Order, "quantity": v.Quantity, "first": v.First, "printed": v.Printed, "first_labels": v.Samples, "values": v.Values,
		"used": v.Used, "destroyed": v.Destroyed, "kept": v.Kept, "obstacle": v.Obstacle, "barcodes": v.Preview.Drawing.Codes}
	if v.Status == domain.Closed {
		out["difference"] = v.Difference()
	}
	if v.Reprint() {
		out["reprint_of"] = v.Original.Number
	}
	return out
}

func (h *handler) apiJobCreate(c *web.Ctx) error {
	var in struct {
		Item     string            `json:"item"`
		Template string            `json:"template"`
		Printer  string            `json:"printer"`
		Order    string            `json:"order"`
		Quantity int               `json:"quantity"`
		Base     string            `json:"base_date"`
		Values   map[string]string `json:"values"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if len([]rune(in.Order)) > 40 {
		return fault.Invalid("order", "The order has at most 40 characters.")
	}
	i, ok, err := h.itemByCode(in.Item)
	if err != nil {
		return err
	}
	if !ok {
		return fault.Invalid("item", "There is no item %q.", in.Item)
	}
	v := domain.Job{ItemID: i.ID, Order: strings.TrimSpace(in.Order), Quantity: in.Quantity, Values: in.Values}
	templates, err := h.svc.Templates("", false)
	if err != nil {
		return err
	}
	for _, t := range templates {
		if strings.EqualFold(t.Code, in.Template) {
			v.TemplateID = t.ID
		}
	}
	if v.TemplateID == 0 {
		return fault.Invalid("template", "There is no template %q in use.", in.Template)
	}
	printers, err := h.svc.Printers(true)
	if err != nil {
		return err
	}
	for _, p := range printers {
		if strings.EqualFold(p.Code, in.Printer) {
			v.PrinterID = p.ID
		}
	}
	if v.PrinterID == 0 {
		return fault.Invalid("printer", "There is no printer %q in use.", in.Printer)
	}
	if in.Base == "" {
		in.Base = web.FormatDate(time.Now())
	}
	if v.Base, err = time.ParseInLocation("2006-01-02", in.Base, time.Local); err != nil {
		return fault.Invalid("base_date", "base_date must be a date such as 2026-01-31.")
	}
	id, err := h.svc.CreateJob(actor(c), v)
	if err != nil {
		return err
	}
	job, err := h.svc.Job(id, 0)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusCreated, jobJSON(job))
}

func (h *handler) apiJob(c *web.Ctx) error {
	v, err := h.svc.JobByNumber(c.R.PathValue("number"))
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, jobJSON(v))
}

// apiDeliveries lists what waits to be printed, for a program that feeds
// printers which this application cannot reach.
func (h *handler) apiDeliveries(c *web.Ctx) error {
	all, err := h.svc.Outputs(domain.OutOpen, time.Time{}, time.Time{})
	if err != nil {
		return err
	}
	out := []map[string]any{}
	for _, o := range all {
		if p := c.Query("printer"); p != "" && !strings.EqualFold(p, o.Printer.Code) {
			continue
		}
		out = append(out, map[string]any{"id": o.ID, "job": o.Job.Number, "printer": o.Printer.Code, "first_label": o.Sample, "from": o.From, "count": o.Count, "created_at": o.CreatedAt})
	}
	return c.JSON(http.StatusOK, map[string]any{"deliveries": out})
}

func (h *handler) apiZPL(c *web.Ctx) error {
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

func (h *handler) apiConfirm(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	var in struct {
		CameOut *int `json:"came_out"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if in.CameOut == nil {
		return fault.Invalid("came_out", "Say how many labels came out.")
	}
	job, err := h.svc.Confirm(actor(c), id, *in.CameOut)
	if err != nil {
		return err
	}
	v, err := h.svc.Job(job, 0)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, jobJSON(v))
}
