// Command tool-crib-management-system runs the counter of a tool crib: issues,
// returns, stock, gauges, calibration and purchasing.
package main

import (
	"log"

	"zenvosoft.com/tool-crib-management-system/internal/domain"
	"zenvosoft.com/tool-crib-management-system/internal/handlers"
	"zenvosoft.com/tool-crib-management-system/internal/platform/auth"
	"zenvosoft.com/tool-crib-management-system/internal/platform/web"
	"zenvosoft.com/tool-crib-management-system/ui"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	app, err := web.New(web.Config{
		Name:      "Tool Crib",
		Tagline:   "Know which tool is where, who has it, what it cost and when to buy more.",
		Accent:    "#9a3412",
		Port:      8005,
		RoleNames: map[string]string{auth.Operator: "Crib attendant", auth.Supervisor: "Crib supervisor"},
		Nav: []web.NavItem{
			{Label: "Dashboard", Path: "/dashboard", Role: auth.Viewer},
			{Label: "Issue a tool", Path: "/issue", Role: auth.Operator},
			{Label: "Returns and open issues", Path: "/issues", Role: auth.Viewer},
			{Label: "Cutting tools", Path: "/items", Role: auth.Viewer},
			{Label: "Gauges", Path: "/gauges", Role: auth.Viewer},
			{Label: "Reorder", Path: "/reorder", Role: auth.Viewer},
			{Label: "Purchase orders", Path: "/orders", Role: auth.Viewer},
			{Label: "Stock ledger", Path: "/movements", Role: auth.Viewer},
			{Label: "Usage and cost", Path: "/reports/usage", Role: auth.Viewer},
			{Label: "People", Path: "/people", Role: auth.Viewer},
			{Label: "Suppliers", Path: "/suppliers", Role: auth.Viewer},
		},
		Templates: ui.Templates,
		Static:    ui.Static,
	})
	if err != nil {
		return err
	}
	handlers.Register(app, domain.New(app.DB, app.Audit))
	return app.Run()
}
