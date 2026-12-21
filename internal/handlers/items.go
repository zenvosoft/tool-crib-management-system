package handlers

import (
	"zenvosoft.com/tool-crib-management-system/internal/domain"
	"zenvosoft.com/tool-crib-management-system/internal/platform/web"
)

var categoryOptions = []web.Option{
	{Value: "insert", Label: "Indexable insert"},
	{Value: "drill", Label: "Drill"},
	{Value: "endmill", Label: "End mill"},
	{Value: "tap", Label: "Tap or thread tool"},
	{Value: "reamer", Label: "Reamer or boring tool"},
	{Value: "holder", Label: "Holder or collet"},
	{Value: "abrasive", Label: "Abrasive"},
	{Value: "other", Label: "Other"},
}

func categoryName(key string) string {
	for _, o := range categoryOptions {
		if o.Value == key {
			return o.Label
		}
	}
	return key
}

var levelOptions = []web.Option{
	{Value: "low", Label: "Low or out of stock"},
	{Value: "out", Label: "Out of stock"},
	{Value: "inactive", Label: "Not in use"},
}

type itemListPage struct {
	F          *web.Form
	Rows       []domain.ItemRow
	Pager      web.Pager
	Categories []web.Option
	Levels     []web.Option
	Export     string
}

func (s *server) itemList(c *web.Ctx) error {
	rows, err := s.svc.Items(c.Query("q"), c.Query("category"), c.Query("level"))
	if err != nil {
		return err
	}
	d := itemListPage{Categories: categoryOptions, Levels: levelOptions, Export: exportLink(c, "/items/export.csv")}
	d.F = web.NewForm(map[string]string{"q": c.Query("q"), "category": c.Query("category"), "level": c.Query("level")})
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("items", "Cutting tools", d)
}

func (s *server) itemExport(c *web.Ctx) error {
	rows, err := s.svc.Items(c.Query("q"), c.Query("category"), c.Query("level"))
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, []string{
			r.Number, r.Description, categoryName(r.Category), r.Manufacturer, r.MakerPart, r.Bin, r.Supplier.Name,
			whole(r.OnHand), whole(r.Min), whole(r.Max), whole(r.OnOrder), web.FormatFloat(r.Cost), money(r.Value()), stamp(r.CountedAt),
		})
	}
	return c.CSV("cutting-tools.csv", []string{
		"number", "description", "category", "manufacturer", "maker_part", "bin", "supplier",
		"on_hand", "min", "max", "on_order", "average_cost", "stock_value", "counted_utc",
	}, out)
}

type itemPage struct {
	domain.ItemView
	Category string
	Shown    []domain.Movement
	Pager    web.Pager
}

func (s *server) itemView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.ItemByID(id)
	if err != nil {
		return err
	}
	d := itemPage{ItemView: v, Category: categoryName(v.Category)}
	d.Shown, d.Pager = web.Paginate(c, v.Movements, 25)
	return c.Render("item", v.Label(), d)
}

type itemFormPage struct {
	recordForm
	New        bool
	Categories []web.Option
	Suppliers  []web.Option
}

func (s *server) itemForm(f *web.Form, id int64) (itemFormPage, error) {
	d := itemFormPage{Categories: categoryOptions, New: id == 0}
	d.recordForm = recordForm{F: f, Title: "Add cutting tool", Action: "/items/new", Back: "/items"}
	if id != 0 {
		d.recordForm = recordForm{F: f, Title: "Edit cutting tool", Action: path("/items/%d/edit", id), Back: path("/items/%d", id)}
	}
	var err error
	d.Suppliers, err = s.supplierOptions(id == 0)
	return d, err
}

func (s *server) supplierOptions(activeOnly bool) ([]web.Option, error) {
	list, err := s.svc.Suppliers(activeOnly)
	if err != nil {
		return nil, err
	}
	out := make([]web.Option, 0, len(list))
	for _, x := range list {
		label := x.Name
		if !x.Active {
			label += " (not in use)"
		}
		out = append(out, web.Option{Value: web.IDString(x.ID), Label: label})
	}
	return out, nil
}

func readItem(f *web.Form) domain.Item {
	return domain.Item{
		Number:       f.Text("number", "Item number", 40, true),
		Description:  f.Text("description", "Description", 120, true),
		Category:     f.Choice("category", "Category", categoryOptions, true),
		Manufacturer: f.Text("manufacturer", "Manufacturer", 60, false),
		MakerPart:    f.Text("maker_part", "Manufacturer's part number", 60, false),
		Bin:          f.Text("bin", "Bin", 30, true),
		SupplierID:   f.ID("supplier_id", "Supplier", false),
		Min:          f.Int("min", "Minimum", 0, maxQty, false),
		Max:          f.Int("max", "Maximum", 0, maxQty, false),
		Pack:         f.Int("pack", "Pack size", 1, maxQty, false),
	}
}

func (s *server) itemNew(c *web.Ctx) error {
	d, err := s.itemForm(web.NewForm(map[string]string{"pack": "1"}), 0)
	if err != nil {
		return err
	}
	return c.Render("item_form", d.Title, d)
}

func (s *server) itemCreate(c *web.Ctx) error {
	f := c.Form()
	in := readItem(f)
	in.OnHand = f.Int("on_hand", "Opening stock", 0, maxQty, false)
	in.Cost = f.Float("cost", "Cost per piece", 0, maxCost, true)
	if f.OK() {
		id, err := s.svc.CreateItem(c.Actor(), in)
		if err == nil {
			return c.Redirect(path("/items/%d", id), "ok", "Cutting tool added.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d, err := s.itemForm(f, 0)
	if err != nil {
		return err
	}
	return c.RenderInvalid("item_form", d.Title, d)
}

func (s *server) itemEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.ItemByID(id)
	if err != nil {
		return err
	}
	d, err := s.itemForm(web.NewForm(map[string]string{
		"number": v.Number, "description": v.Description, "category": v.Category, "manufacturer": v.Manufacturer,
		"maker_part": v.MakerPart, "bin": v.Bin, "supplier_id": web.IDString(v.SupplierID),
		"min": whole(v.Min), "max": whole(v.Max), "pack": whole(v.Pack), "active": web.Checked(v.Active),
	}), id)
	if err != nil {
		return err
	}
	return c.Render("item_form", d.Title, d)
}

func (s *server) itemUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	in := readItem(f)
	in.Active = f.Bool("active")
	if f.OK() {
		err := s.svc.UpdateItem(c.Actor(), id, in)
		if err == nil {
			return c.Redirect(path("/items/%d", id), "ok", "Cutting tool saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d, err := s.itemForm(f, id)
	if err != nil {
		return err
	}
	return c.RenderInvalid("item_form", d.Title, d)
}

type countPage struct {
	F    *web.Form
	Item domain.ItemView
}

func (s *server) itemCountForm(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.ItemByID(id)
	if err != nil {
		return err
	}
	return c.Render("item_count", "Stock count", countPage{F: web.NewForm(nil), Item: v})
}

func (s *server) itemCount(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	expected := f.Int("expected", "System quantity", 0, maxQty*10, true)
	counted := f.Int("counted", "Counted quantity", 0, maxQty, true)
	reason := f.Text("reason", "Reason", 300, false)
	if f.OK() {
		err := s.svc.CountItem(c.Actor(), id, expected, counted, reason)
		if err == nil {
			return c.Redirect(path("/items/%d", id), "ok", "Count booked.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	v, err := s.svc.ItemByID(id)
	if err != nil {
		return err
	}
	return c.RenderInvalid("item_count", "Stock count", countPage{F: f, Item: v})
}

func (s *server) itemScrap(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	qty := f.Int("qty", "Quantity", 1, maxQty, true)
	reason := f.Text("reason", "Reason", 300, true)
	if err := formFault(f); err != nil {
		return err
	}
	if err := s.svc.ScrapItem(c.Actor(), id, qty, reason); err != nil {
		return err
	}
	return c.Redirect(path("/items/%d", id), "ok", "Scrap booked.")
}

type countSheetPage struct {
	Bin   string
	Items []domain.Item
}

func (s *server) countSheet(c *web.Ctx) error {
	items, err := s.svc.CountSheet(c.Query("bin"))
	if err != nil {
		return err
	}
	return c.Render("count_sheet", "Count sheet", countSheetPage{Bin: c.Query("bin"), Items: items})
}

var movementKinds = []web.Option{
	{Value: domain.MoveOpening, Label: "Opening stock"},
	{Value: domain.MoveReceipt, Label: "Received"},
	{Value: domain.MoveIssue, Label: "Issued"},
	{Value: domain.MoveReturn, Label: "Returned good"},
	{Value: domain.MoveScrap, Label: "Scrapped"},
	{Value: domain.MoveAdjust, Label: "Count adjustment"},
}

type movementListPage struct {
	F      *web.Form
	Rows   []domain.MovementRow
	Pager  web.Pager
	Kinds  []web.Option
	Export string
}

func (s *server) movements(c *web.Ctx) ([]domain.MovementRow, error) {
	return s.svc.Movements(c.Query("q"), c.Query("kind"), queryDate(c, "from"), dayAfter(queryDate(c, "to")))
}

func (s *server) movementList(c *web.Ctx) error {
	rows, err := s.movements(c)
	if err != nil {
		return err
	}
	d := movementListPage{Kinds: movementKinds, Export: exportLink(c, "/movements/export.csv")}
	d.F = web.NewForm(map[string]string{"q": c.Query("q"), "kind": c.Query("kind"), "from": c.Query("from"), "to": c.Query("to")})
	d.Rows, d.Pager = web.Paginate(c, rows, 50)
	return c.Render("movements", "Stock ledger", d)
}

func (s *server) movementExport(c *web.Ctx) error {
	rows, err := s.movements(c)
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, []string{
			stamp(r.CreatedAt), r.Item.Number, r.Item.Description, r.KindText(), whole(r.Qty), whole(r.Balance),
			web.FormatFloat(r.UnitCost), web.IDString(r.IssueID), web.IDString(r.OrderID), r.By, r.Note,
		})
	}
	return c.CSV("stock-ledger.csv", []string{
		"time_utc", "item", "description", "movement", "change", "balance", "unit_cost", "issue", "order", "by", "note",
	}, out)
}
