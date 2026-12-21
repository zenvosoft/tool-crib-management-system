// Package handlers connects the web pages and the API to the domain.
package handlers

import (
	"fmt"
	"sort"
	"strconv"
	"time"

	"zenvosoft.com/tool-crib-management-system/internal/domain"
	"zenvosoft.com/tool-crib-management-system/internal/platform/auth"
	"zenvosoft.com/tool-crib-management-system/internal/platform/fault"
	"zenvosoft.com/tool-crib-management-system/internal/platform/web"
)

const (
	maxQty  = 1_000_000
	maxCost = 1_000_000
)

type server struct {
	svc *domain.Service
}

// Register adds every route of the application.
func Register(app *web.App, svc *domain.Service) {
	s := &server{svc: svc}

	app.Page("GET /dashboard", auth.Viewer, s.dashboard)

	app.Page("GET /items", auth.Viewer, s.itemList)
	app.Page("GET /items/export.csv", auth.Viewer, s.itemExport)
	app.Page("GET /items/new", auth.Supervisor, s.itemNew)
	app.Page("POST /items/new", auth.Supervisor, s.itemCreate)
	app.Page("GET /items/{id}", auth.Viewer, s.itemView)
	app.Page("GET /items/{id}/edit", auth.Supervisor, s.itemEdit)
	app.Page("POST /items/{id}/edit", auth.Supervisor, s.itemUpdate)
	app.Page("GET /items/{id}/count", auth.Supervisor, s.itemCountForm)
	app.Page("POST /items/{id}/count", auth.Supervisor, s.itemCount)
	app.Page("POST /items/{id}/scrap", auth.Operator, s.itemScrap)
	app.Page("GET /counts", auth.Viewer, s.countSheet)
	app.Page("GET /movements", auth.Viewer, s.movementList)
	app.Page("GET /movements/export.csv", auth.Viewer, s.movementExport)

	app.Page("GET /gauges", auth.Viewer, s.gaugeList)
	app.Page("GET /gauges/export.csv", auth.Viewer, s.gaugeExport)
	app.Page("GET /gauges/new", auth.Supervisor, s.gaugeNew)
	app.Page("POST /gauges/new", auth.Supervisor, s.gaugeCreate)
	app.Page("GET /gauges/{id}", auth.Viewer, s.gaugeView)
	app.Page("GET /gauges/{id}/edit", auth.Supervisor, s.gaugeEdit)
	app.Page("POST /gauges/{id}/edit", auth.Supervisor, s.gaugeUpdate)
	app.Page("POST /gauges/{id}/status", auth.Operator, s.gaugeStatus)
	app.Page("GET /gauges/{id}/calibration", auth.Supervisor, s.calibrationForm)
	app.Page("POST /gauges/{id}/calibration", auth.Supervisor, s.calibrationSave)

	app.Page("GET /issue", auth.Operator, s.issueForm)
	app.Page("POST /issue", auth.Operator, s.issueCreate)
	app.Page("GET /issues", auth.Viewer, s.issueList)
	app.Page("GET /issues/export.csv", auth.Viewer, s.issueExport)
	app.Page("GET /issues/{id}", auth.Viewer, s.issueView)
	app.Page("POST /issues/{id}/return", auth.Operator, s.issueReturn)
	app.Page("POST /issues/{id}/extend", auth.Operator, s.issueExtend)

	app.Page("GET /people", auth.Viewer, s.personList)
	app.Page("GET /people/new", auth.Operator, s.personNew)
	app.Page("POST /people/new", auth.Operator, s.personCreate)
	app.Page("GET /people/{id}", auth.Viewer, s.personView)
	app.Page("GET /people/{id}/edit", auth.Operator, s.personEdit)
	app.Page("POST /people/{id}/edit", auth.Operator, s.personUpdate)

	app.Page("GET /suppliers", auth.Viewer, s.supplierList)
	app.Page("GET /suppliers/new", auth.Supervisor, s.supplierNew)
	app.Page("POST /suppliers/new", auth.Supervisor, s.supplierCreate)
	app.Page("GET /suppliers/{id}/edit", auth.Supervisor, s.supplierEdit)
	app.Page("POST /suppliers/{id}/edit", auth.Supervisor, s.supplierUpdate)

	app.Page("GET /reorder", auth.Viewer, s.reorderList)
	app.Page("POST /reorder", auth.Supervisor, s.reorderCreate)
	app.Page("GET /orders", auth.Viewer, s.orderList)
	app.Page("GET /orders/new", auth.Supervisor, s.orderNew)
	app.Page("POST /orders/new", auth.Supervisor, s.orderCreate)
	app.Page("GET /orders/{id}", auth.Viewer, s.orderView)
	app.Page("POST /orders/{id}/lines", auth.Supervisor, s.orderSetLine)
	app.Page("POST /orders/{id}/lines/{line}/delete", auth.Supervisor, s.orderRemoveLine)
	app.Page("POST /orders/{id}/place", auth.Supervisor, s.orderPlace)
	app.Page("POST /orders/{id}/end", auth.Supervisor, s.orderEnd)
	app.Page("POST /orders/{id}/receive", auth.Operator, s.orderReceive)

	app.Page("GET /reports/usage", auth.Viewer, s.usageReport)
	app.Page("GET /reports/usage/export.csv", auth.Viewer, s.usageExport)

	app.API("GET /api/v1/items", auth.Viewer, s.apiItems)
	app.API("GET /api/v1/gauges", auth.Viewer, s.apiGauges)
	app.API("POST /api/v1/issues", auth.Operator, s.apiIssueCreate)
	app.API("GET /api/v1/issues/{id}", auth.Viewer, s.apiIssueView)
	app.API("POST /api/v1/issues/{id}/return", auth.Operator, s.apiIssueReturn)
}

func (s *server) dashboard(c *web.Ctx) error {
	d, err := s.svc.DashboardData()
	if err != nil {
		return err
	}
	return c.Render("dashboard", "Dashboard", d)
}

// recordForm is the data of a simple add or edit page.
type recordForm struct {
	F      *web.Form
	Title  string
	Action string
	Back   string
}

// formFault turns the errors of a small form without its own page into one
// message, which is shown on the page the form came from.
func formFault(f *web.Form) error {
	if f.OK() {
		return nil
	}
	messages := make([]string, 0, len(f.Errors))
	for _, m := range f.Errors {
		messages = append(messages, m)
	}
	sort.Strings(messages)
	return fault.Invalid("", "%s", messages[0])
}

func queryID(c *web.Ctx, name string) int64 {
	id, err := strconv.ParseInt(c.Query(name), 10, 64)
	if err != nil || id < 1 {
		return 0
	}
	return id
}

// queryDate reads a local calendar date from the address, or the zero time.
func queryDate(c *web.Ctx, name string) time.Time {
	t, err := time.ParseInLocation("2006-01-02", c.Query(name), time.Local)
	if err != nil {
		return time.Time{}
	}
	return t
}

// dayAfter turns an inclusive end date into an exclusive limit.
func dayAfter(t time.Time) time.Time {
	if t.IsZero() {
		return t
	}
	return t.AddDate(0, 0, 1)
}

// period reads from and to, defaulting to the last 30 days. Both are dates.
func period(c *web.Ctx) (from, to time.Time) {
	if to = queryDate(c, "to"); to.IsZero() {
		to = domain.Today()
	}
	if from = queryDate(c, "from"); from.IsZero() {
		from = to.AddDate(0, 0, -29)
	}
	return from, to
}

func exportLink(c *web.Ctx, path string) string {
	if c.R.URL.RawQuery == "" {
		return path
	}
	return path + "?" + c.R.URL.RawQuery
}

// stamp formats a time for exports and the API; zero gives "".
func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func whole(n int64) string { return strconv.FormatInt(n, 10) }

func money(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }

func path(format string, id int64) string { return fmt.Sprintf(format, id) }
