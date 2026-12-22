// Command label-printing-management-system controls label templates and the
// data on them, and accounts for every printed label.
package main

import (
	"log"

	"zenvosoft.com/label-printing-management-system/internal/domain"
	"zenvosoft.com/label-printing-management-system/internal/handlers"
	"zenvosoft.com/label-printing-management-system/internal/platform/auth"
	"zenvosoft.com/label-printing-management-system/internal/platform/web"
	"zenvosoft.com/label-printing-management-system/ui"
)

func main() {
	app, err := web.New(web.Config{
		Name:      "Label Printing Management",
		Tagline:   "Approved templates, approved data, every label accounted for",
		Accent:    "#9a3412",
		Port:      8106,
		RoleNames: map[string]string{auth.Operator: "Label operator", auth.Supervisor: "Label manager"},
		Nav: []web.NavItem{
			{Label: "Dashboard", Path: "/dashboard", Role: auth.Viewer},
			{Label: "Print jobs", Path: "/jobs", Role: auth.Viewer},
			{Label: "Items", Path: "/items", Role: auth.Viewer},
			{Label: "Templates", Path: "/templates", Role: auth.Viewer},
			{Label: "Printers and stock", Path: "/printers", Role: auth.Viewer},
			{Label: "Data fields", Path: "/fields", Role: auth.Viewer},
			{Label: "Reports", Path: "/reports", Role: auth.Viewer},
			{Label: "Settings", Path: "/settings", Role: auth.Supervisor},
		},
		Templates: ui.Templates,
		Static:    ui.Static,
	})
	if err != nil {
		log.Fatal(err)
	}
	svc := domain.New(app.DB, app.Audit)
	handlers.Register(app, svc)
	app.OnStart(svc.Start)
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
