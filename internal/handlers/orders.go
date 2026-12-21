package handlers

import (
	"strconv"
	"strings"
	"time"

	"zenvosoft.com/tool-crib-management-system/internal/domain"
	"zenvosoft.com/tool-crib-management-system/internal/platform/store"
	"zenvosoft.com/tool-crib-management-system/internal/platform/web"
)

func (s *server) supplierList(c *web.Ctx) error {
	list, err := s.svc.Suppliers(false)
	if err != nil {
		return err
	}
	return c.Render("suppliers", "Suppliers", list)
}

func supplierForm(f *web.Form, id int64) recordForm {
	if id == 0 {
		return recordForm{F: f, Title: "Add supplier", Action: "/suppliers/new", Back: "/suppliers"}
	}
	return recordForm{F: f, Title: "Edit supplier", Action: path("/suppliers/%d/edit", id), Back: "/suppliers"}
}

func readSupplier(f *web.Form) domain.Supplier {
	return domain.Supplier{
		Name:    f.Text("name", "Name", 100, true),
		Contact: f.Text("contact", "Contact person", 100, false),
		Email:   f.Text("email", "Email", 120, false),
		Phone:   f.Text("phone", "Phone", 40, false),
		Active:  f.Bool("active"),
	}
}

func (s *server) supplierNew(c *web.Ctx) error {
	d := supplierForm(web.NewForm(map[string]string{"active": "on"}), 0)
	return c.Render("supplier_form", d.Title, d)
}

func (s *server) supplierCreate(c *web.Ctx) error { return s.supplierSave(c, 0) }

func (s *server) supplierEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	x, err := s.svc.SupplierByID(id)
	if err != nil {
		return err
	}
	d := supplierForm(web.NewForm(map[string]string{
		"name": x.Name, "contact": x.Contact, "email": x.Email, "phone": x.Phone, "active": web.Checked(x.Active),
	}), id)
	return c.Render("supplier_form", d.Title, d)
}

func (s *server) supplierUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return s.supplierSave(c, id)
}

func (s *server) supplierSave(c *web.Ctx, id int64) error {
	f := c.Form()
	in := readSupplier(f)
	if f.OK() {
		_, err := s.svc.SaveSupplier(c.Actor(), id, in)
		if err == nil {
			return c.Redirect("/suppliers", "ok", "Supplier saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d := supplierForm(f, id)
	return c.RenderInvalid("supplier_form", d.Title, d)
}

func (s *server) reorderList(c *web.Ctx) error {
	list, err := s.svc.Suggestions()
	if err != nil {
		return err
	}
	return c.Render("reorder", "Reorder", list)
}

func (s *server) reorderCreate(c *web.Ctx) error {
	var ids []int64
	for _, v := range c.R.PostForm["item"] {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	n, err := s.svc.OrderSuggestions(c.Actor(), ids)
	if err != nil {
		return err
	}
	return c.Redirect("/orders?status=draft", "ok", strconv.Itoa(n)+" item(s) put on draft orders. Check them and place them.")
}

var orderStatuses = []web.Option{
	{Value: "open", Label: "Waiting for goods"},
	{Value: domain.OrderDraft, Label: "Draft"},
	{Value: domain.OrderPlaced, Label: "Ordered"},
	{Value: domain.OrderPartial, Label: "Partially received"},
	{Value: domain.OrderReceived, Label: "Received"},
	{Value: domain.OrderClosed, Label: "Closed short"},
	{Value: domain.OrderCancelled, Label: "Cancelled"},
}

type orderListPage struct {
	F        *web.Form
	Rows     []domain.OrderRow
	Pager    web.Pager
	Statuses []web.Option
}

func (s *server) orderList(c *web.Ctx) error {
	rows, err := s.svc.Orders(c.Query("status"))
	if err != nil {
		return err
	}
	d := orderListPage{Statuses: orderStatuses, F: web.NewForm(map[string]string{"status": c.Query("status")})}
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("orders", "Purchase orders", d)
}

type orderNewPage struct {
	F         *web.Form
	Suppliers []web.Option
}

func (s *server) orderNew(c *web.Ctx) error {
	options, err := s.supplierOptions(true)
	if err != nil {
		return err
	}
	return c.Render("order_new", "New purchase order", orderNewPage{F: web.NewForm(nil), Suppliers: options})
}

func (s *server) orderCreate(c *web.Ctx) error {
	options, err := s.supplierOptions(true)
	if err != nil {
		return err
	}
	f := c.Form()
	f.Choice("supplier_id", "Supplier", options, true)
	supplierID := f.ID("supplier_id", "Supplier", true)
	note := f.Text("note", "Note", 500, false)
	if f.OK() {
		id, err := s.svc.CreateOrder(c.Actor(), supplierID, note)
		if err == nil {
			return c.Redirect(path("/orders/%d", id), "ok", "Draft order created. Now add the lines.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("order_new", "New purchase order", orderNewPage{F: f, Suppliers: options})
}

type orderPage struct {
	domain.OrderView
	Catalogue []domain.ItemRow // choices while the order is a draft
	Tomorrow  string
}

func (s *server) orderView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.OrderByID(id)
	if err != nil {
		return err
	}
	d := orderPage{OrderView: v, Tomorrow: web.FormatDate(domain.Today().AddDate(0, 0, 1))}
	if v.Status == domain.OrderDraft {
		if d.Catalogue, err = s.svc.Items("", "", ""); err != nil {
			return err
		}
	}
	return c.Render("order", v.Number(), d)
}

func (s *server) orderSetLine(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	item := f.Text("item", "Item", 40, true)
	qty := f.Int("qty", "Quantity", 1, maxQty, true)
	price := f.Float("price", "Price per piece", 0, maxCost, true)
	if err := formFault(f); err != nil {
		return err
	}
	if err := s.svc.SetLine(c.Actor(), id, item, qty, price); err != nil {
		return err
	}
	return c.Redirect(path("/orders/%d", id), "ok", "Line saved.")
}

func (s *server) orderRemoveLine(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	line, err := strconv.ParseInt(c.R.PathValue("line"), 10, 64)
	if err != nil {
		return store.ErrNotFound
	}
	if err := s.svc.RemoveLine(c.Actor(), id, line); err != nil {
		return err
	}
	return c.Redirect(path("/orders/%d", id), "ok", "Line removed.")
}

func (s *server) orderPlace(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	expected := f.Date("expected", "Expected delivery", true)
	if err := formFault(f); err != nil {
		return err
	}
	if err := s.svc.PlaceOrder(c.Actor(), id, expected); err != nil {
		return err
	}
	return c.Redirect(path("/orders/%d", id), "ok", "Marked as ordered. Print it or send it to the supplier now.")
}

func (s *server) orderEnd(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	reason := f.Text("reason", "Reason", 300, true)
	if err := formFault(f); err != nil {
		return err
	}
	if err := s.svc.EndOrder(c.Actor(), id, reason); err != nil {
		return err
	}
	return c.Redirect(path("/orders/%d", id), "ok", "Order closed.")
}

func (s *server) orderReceive(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	note := f.Text("delivery_note", "Delivery note", 60, true)
	quantities := make(map[int64]int64)
	for key := range f.Values {
		raw, isLine := strings.CutPrefix(key, "line_")
		if !isLine {
			continue
		}
		line, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return store.ErrNotFound
		}
		quantities[line] = f.Int(key, "Received quantity", 0, maxQty, false)
	}
	if err := formFault(f); err != nil {
		return err
	}
	if err := s.svc.Receive(c.Actor(), id, quantities, note); err != nil {
		return err
	}
	return c.Redirect(path("/orders/%d", id), "ok", "Delivery booked into stock.")
}

var usageGroups = []web.Option{
	{Value: domain.ByJob, Label: "Job"},
	{Value: domain.ByPerson, Label: "Person"},
	{Value: domain.ByMachine, Label: "Machine"},
	{Value: domain.ByItem, Label: "Tool"},
}

type usagePage struct {
	F      *web.Form
	By     string
	Rows   []domain.UsageRow
	Pager  web.Pager
	Total  float64
	Top    []web.Point
	Groups []web.Option
	Export string
}

func usageGroup(c *web.Ctx) (value, label string) {
	for _, g := range usageGroups {
		if g.Value == c.Query("by") {
			return g.Value, g.Label
		}
	}
	return usageGroups[0].Value, usageGroups[0].Label
}

func (s *server) usage(c *web.Ctx) (rows []domain.UsageRow, from, to time.Time, err error) {
	by, _ := usageGroup(c)
	from, to = period(c)
	rows, err = s.svc.Usage(by, from, dayAfter(to))
	return rows, from, to, err
}

func (s *server) usageReport(c *web.Ctx) error {
	rows, from, to, err := s.usage(c)
	if err != nil {
		return err
	}
	by, label := usageGroup(c)
	d := usagePage{By: label, Groups: usageGroups, Export: exportLink(c, "/reports/usage/export.csv")}
	d.F = web.NewForm(map[string]string{"by": by, "from": web.FormatDate(from), "to": web.FormatDate(to)})
	for i, r := range rows {
		d.Total += r.Cost
		if i < 10 && r.Cost > 0 {
			d.Top = append(d.Top, web.Point{Label: r.Name, Value: r.Cost, Text: money(r.Cost)})
		}
	}
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("usage", "Usage and cost", d)
}

func (s *server) usageExport(c *web.Ctx) error {
	rows, _, _, err := s.usage(c)
	if err != nil {
		return err
	}
	by, _ := usageGroup(c)
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, []string{
			r.Name, strconv.Itoa(r.Issues), whole(r.Issued), whole(r.Good), whole(r.Worn), whole(r.Broken), whole(r.Lost),
			strconv.FormatFloat(r.BreakageRate(), 'f', 1, 64), money(r.Cost),
		})
	}
	return c.CSV("tool-usage.csv", []string{by, "issues", "issued", "returned_good", "worn", "broken", "lost", "breakage_pct", "cost"}, out)
}
