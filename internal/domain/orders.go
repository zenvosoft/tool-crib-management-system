package domain

import (
	"fmt"
	"sort"
	"time"

	"zenvosoft.com/tool-crib-management-system/internal/platform/audit"
	"zenvosoft.com/tool-crib-management-system/internal/platform/fault"
	"zenvosoft.com/tool-crib-management-system/internal/platform/store"
)

// Suppliers lists suppliers by name.
func (s *Service) Suppliers(activeOnly bool) ([]Supplier, error) {
	var out []Supplier
	err := s.db.View(func(tx *store.Tx) error {
		out = s.suppliers.List(tx, func(x Supplier) bool { return x.Active || !activeOnly })
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out, err
}

// SupplierByID returns one supplier.
func (s *Service) SupplierByID(id int64) (Supplier, error) {
	var x Supplier
	err := s.db.View(func(tx *store.Tx) error {
		var err error
		x, err = s.suppliers.Get(tx, id)
		return err
	})
	return x, err
}

// SaveSupplier adds a supplier (id 0) or changes one.
func (s *Service) SaveSupplier(actor string, id int64, in Supplier) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.suppliers.First(tx, func(x Supplier) bool { return code(x.Name) == code(in.Name) && x.ID != id }); dup {
			return fault.Invalid("name", "There is already a supplier with this name.")
		}
		var x Supplier
		if id != 0 {
			var err error
			if x, err = s.suppliers.Get(tx, id); err != nil {
				return err
			}
		}
		x.Name, x.Contact, x.Email, x.Phone, x.Active = in.Name, in.Contact, in.Email, in.Phone, in.Active
		if id == 0 {
			if err := s.suppliers.Insert(tx, &x); err != nil {
				return err
			}
			id = x.ID
			return s.audit.Add(tx, actor, "created", "supplier", id, x.Name)
		}
		if err := s.suppliers.Update(tx, &x); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "updated", "supplier", id, fmt.Sprintf("%s, active %t", x.Name, x.Active))
	})
	return id, err
}

// Suggestion is an item that should be reordered.
type Suggestion struct {
	ItemRow
	Projected int64 // on hand + on order + on draft orders
	Suggest   int64
}

// Amount is suggested quantity x average cost.
func (x Suggestion) Amount() float64 { return float64(x.Suggest) * x.Cost }

// suggest applies the min/max rule. When on hand + on order + draft has fallen
// to the minimum or below, order up to the maximum, rounded up to full packs.
func suggest(r ItemRow) (Suggestion, bool) {
	x := Suggestion{ItemRow: r, Projected: r.OnHand + r.OnOrder + r.OnDraft}
	if !r.Active || r.Max == 0 || x.Projected > r.Min {
		return x, false
	}
	pack := max(1, r.Pack)
	x.Suggest = (r.Max - x.Projected + pack - 1) / pack * pack
	return x, x.Suggest > 0
}

func (s *Service) suggestions(tx *store.Tx) []Suggestion {
	var out []Suggestion
	for _, r := range s.itemRows(tx, func(i Item) bool { return i.Active && i.Max > 0 }) {
		if x, ok := suggest(r); ok {
			out = append(out, x)
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Supplier.Name < out[b].Supplier.Name })
	return out
}

// Suggestions lists what should be reordered now, by supplier.
func (s *Service) Suggestions() ([]Suggestion, error) {
	var out []Suggestion
	err := s.db.View(func(tx *store.Tx) error {
		out = s.suggestions(tx)
		return nil
	})
	return out, err
}

// OrderSuggestions puts the suggested quantities of the chosen items on draft
// orders, one per supplier. An existing draft for the supplier is extended.
// It returns the number of lines added.
func (s *Service) OrderSuggestions(actor string, itemIDs []int64) (int, error) {
	if len(itemIDs) == 0 {
		return 0, fault.Invalid("", "Tick at least one item.")
	}
	chosen := make(map[int64]bool, len(itemIDs))
	for _, id := range itemIDs {
		chosen[id] = true
	}
	added := 0
	err := s.db.Update(func(tx *store.Tx) error {
		drafts := make(map[int64]Order)
		for _, x := range s.suggestions(tx) {
			if !chosen[x.ID] {
				continue
			}
			if x.Supplier.ID == 0 || !x.Supplier.Active {
				return fault.Invalid("", "%s has no active supplier. Set one on the item first.", x.Number)
			}
			o, ready := drafts[x.SupplierID]
			if !ready {
				var found bool
				o, found = s.orders.First(tx, func(o Order) bool { return o.SupplierID == x.SupplierID && o.Status == OrderDraft })
				if !found {
					o = Order{SupplierID: x.SupplierID, Status: OrderDraft}
					if err := s.orders.Insert(tx, &o); err != nil {
						return err
					}
					if err := s.audit.Add(tx, actor, "created", "order", o.ID, o.Number()+" for "+x.Supplier.Name+", from reorder suggestions"); err != nil {
						return err
					}
				}
				drafts[x.SupplierID] = o
			}
			// The suggestion already counts what is on the draft, so add to it.
			if err := s.putLine(tx, actor, o, x.Item, x.Suggest, x.Cost, true); err != nil {
				return err
			}
			added++
		}
		if added == 0 {
			return fault.Invalid("", "These items do not need to be reordered any more. Reload the page.")
		}
		return nil
	})
	return added, err
}

// putLine writes an item's line on a draft order. An existing line is
// increased when add is set, or else replaced.
func (s *Service) putLine(tx *store.Tx, actor string, o Order, item Item, qty int64, price float64, add bool) error {
	l, found := s.lines.First(tx, func(l Line) bool { return l.OrderID == o.ID && l.ItemID == item.ID })
	switch {
	case !found:
		l = Line{OrderID: o.ID, ItemID: item.ID, Qty: qty, Price: round4(price)}
		if err := s.lines.Insert(tx, &l); err != nil {
			return err
		}
	default:
		if add {
			l.Qty += qty // keep the price that was agreed on the draft
		} else {
			l.Qty, l.Price = qty, round4(price)
		}
		if err := s.lines.Update(tx, &l); err != nil {
			return err
		}
	}
	return s.audit.Add(tx, actor, "line set", "order", o.ID, fmt.Sprintf("%d x %s at %g", l.Qty, item.Number, l.Price))
}

// OrderRow is an order with the figures a list needs.
type OrderRow struct {
	Order
	Supplier Supplier
	Lines    int
	Total    float64 // sum of quantity x price
}

// Orders lists orders, newest first. status "" means all; "open" means placed
// but not complete.
func (s *Service) Orders(status string) ([]OrderRow, error) {
	var out []OrderRow
	err := s.db.View(func(tx *store.Tx) error {
		out = s.orderRows(tx, func(o Order) bool {
			return status == "" || o.Status == status || (status == "open" && o.Open())
		})
		return nil
	})
	return out, err
}

func (s *Service) orderRows(tx *store.Tx, keep func(Order) bool) []OrderRow {
	orders := s.orders.List(tx, keep)
	counts, totals := make(map[int64]int), make(map[int64]float64)
	for _, l := range s.lines.List(tx, nil) {
		counts[l.OrderID]++
		totals[l.OrderID] += l.Total()
	}
	out := make([]OrderRow, 0, len(orders))
	for n := len(orders) - 1; n >= 0; n-- {
		row := OrderRow{Order: orders[n], Lines: counts[orders[n].ID], Total: totals[orders[n].ID]}
		row.Supplier, _ = s.suppliers.Get(tx, row.SupplierID)
		out = append(out, row)
	}
	return out
}

// LineRow is an order line with its item.
type LineRow struct {
	Line
	Item Item
}

// OrderView is everything on an order's page.
type OrderView struct {
	OrderRow
	Items    []LineRow
	Receipts []MovementRow
	History  []audit.Entry
}

// OrderByID returns an order with its lines and receipts.
func (s *Service) OrderByID(id int64) (OrderView, error) {
	var v OrderView
	err := s.db.View(func(tx *store.Tx) error {
		if _, err := s.orders.Get(tx, id); err != nil {
			return err
		}
		v.OrderRow = s.orderRows(tx, func(o Order) bool { return o.ID == id })[0]
		for _, l := range s.lines.List(tx, func(l Line) bool { return l.OrderID == id }) {
			item, err := s.items.Get(tx, l.ItemID)
			if err != nil {
				return err
			}
			v.Items = append(v.Items, LineRow{Line: l, Item: item})
		}
		for _, m := range s.movements.List(tx, func(m Movement) bool { return m.OrderID == id }) {
			item, err := s.items.Get(tx, m.ItemID)
			if err != nil {
				return err
			}
			v.Receipts = append(v.Receipts, MovementRow{Movement: m, Item: item})
		}
		v.History = s.audit.For(tx, "order", id)
		return nil
	})
	return v, err
}

// CreateOrder starts an empty draft.
func (s *Service) CreateOrder(actor string, supplierID int64, note string) (int64, error) {
	o := Order{SupplierID: supplierID, Status: OrderDraft, Note: note}
	err := s.db.Update(func(tx *store.Tx) error {
		sup, err := s.suppliers.Get(tx, supplierID)
		if err != nil {
			return err
		}
		if !sup.Active {
			return fault.Invalid("supplier_id", "%s is not in use.", sup.Name)
		}
		if err := s.orders.Insert(tx, &o); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "created", "order", o.ID, o.Number()+" for "+sup.Name)
	})
	return o.ID, err
}

func (s *Service) draftOrder(tx *store.Tx, id int64) (Order, error) {
	o, err := s.orders.Get(tx, id)
	if err == nil && o.Status != OrderDraft {
		err = fault.Invalid("", "%s is no longer a draft and cannot be changed.", o.Number())
	}
	return o, err
}

// SetLine adds an item to a draft order or replaces its quantity and price.
func (s *Service) SetLine(actor string, orderID int64, itemNumber string, qty int64, price float64) error {
	return s.db.Update(func(tx *store.Tx) error {
		o, err := s.draftOrder(tx, orderID)
		if err != nil {
			return err
		}
		item, found := s.items.First(tx, func(i Item) bool { return i.Number == code(itemNumber) })
		if !found || !item.Active {
			return fault.Invalid("item", "There is no item in use with the number %s.", code(itemNumber))
		}
		return s.putLine(tx, actor, o, item, qty, price, false)
	})
}

// RemoveLine takes a line off a draft order.
func (s *Service) RemoveLine(actor string, orderID, lineID int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		if _, err := s.draftOrder(tx, orderID); err != nil {
			return err
		}
		l, err := s.lines.Get(tx, lineID)
		if err != nil {
			return err
		}
		if l.OrderID != orderID {
			return store.ErrNotFound
		}
		if err := s.lines.Delete(tx, lineID); err != nil {
			return err
		}
		item, err := s.items.Get(tx, l.ItemID)
		if err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "line removed", "order", orderID, item.Number)
	})
}

// PlaceOrder marks a draft as sent to the supplier.
func (s *Service) PlaceOrder(actor string, id int64, expected time.Time) error {
	return s.db.Update(func(tx *store.Tx) error {
		o, err := s.draftOrder(tx, id)
		if err != nil {
			return err
		}
		if s.lines.Count(tx, func(l Line) bool { return l.OrderID == id }) == 0 {
			return fault.Invalid("", "Add at least one line first.")
		}
		if expected.Before(Today()) {
			return fault.Invalid("expected", "The expected delivery date is in the past.")
		}
		o.Status, o.Expected, o.PlacedAt, o.PlacedBy = OrderPlaced, expected, time.Now().UTC(), actor
		if err := s.orders.Update(tx, &o); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "ordered", "order", id, "expected "+day(expected))
	})
}

// EndOrder cancels an order that has received nothing, or closes a partially
// received one when the rest will not come.
func (s *Service) EndOrder(actor string, id int64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		o, err := s.orders.Get(tx, id)
		if err != nil {
			return err
		}
		action := "cancelled"
		switch o.Status {
		case OrderDraft, OrderPlaced:
			o.Status = OrderCancelled
		case OrderPartial:
			o.Status, action = OrderClosed, "closed short"
		default:
			return fault.Invalid("", "%s is already finished.", o.Number())
		}
		o.ClosedAt = time.Now().UTC()
		if err := s.orders.Update(tx, &o); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, action, "order", id, reason)
	})
}

// Receive books delivered quantities, keyed by line ID, into stock. The
// average cost becomes (stock x old cost + received x price) / new stock.
func (s *Service) Receive(actor string, id int64, quantities map[int64]int64, deliveryNote string) error {
	return s.db.Update(func(tx *store.Tx) error {
		o, err := s.orders.Get(tx, id)
		if err != nil {
			return err
		}
		if !o.Open() {
			return fault.Invalid("", "%s is %s, so nothing can be received.", o.Number(), o.StatusText())
		}
		received, missing := int64(0), int64(0)
		for _, l := range s.lines.List(tx, func(l Line) bool { return l.OrderID == id }) {
			qty := quantities[l.ID]
			item, err := s.items.Get(tx, l.ItemID)
			if err != nil {
				return err
			}
			if qty < 0 || qty > l.Outstanding() {
				return fault.Invalid("", "Only %d of %s are still to come. Book extra pieces with a stock count.", l.Outstanding(), item.Number)
			}
			missing += l.Outstanding() - qty
			if qty == 0 {
				continue
			}
			received += qty
			l.Received += qty
			if err := s.lines.Update(tx, &l); err != nil {
				return err
			}
			item.Cost = round4((float64(item.OnHand)*item.Cost + float64(qty)*l.Price) / float64(item.OnHand+qty))
			m := Movement{Kind: MoveReceipt, Qty: qty, UnitCost: l.Price, OrderID: id, Note: deliveryNote, By: actor}
			if err := s.move(tx, &item, m); err != nil {
				return err
			}
		}
		if received == 0 {
			return fault.Invalid("", "Enter a received quantity for at least one line.")
		}
		o.Status = OrderPartial
		if missing == 0 {
			o.Status, o.ClosedAt = OrderReceived, time.Now().UTC()
		}
		if err := s.orders.Update(tx, &o); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "received", "order", id, fmt.Sprintf("%d pieces, delivery note %s", received, deliveryNote))
	})
}
