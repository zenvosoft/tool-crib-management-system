package domain

import (
	"fmt"
	"sort"
	"time"

	"zenvosoft.com/tool-crib-management-system/internal/platform/audit"
	"zenvosoft.com/tool-crib-management-system/internal/platform/fault"
	"zenvosoft.com/tool-crib-management-system/internal/platform/store"
)

// codeInUse finds an item number or gauge tag. Both share one set of codes, so
// that a scanned label always means one thing.
func (s *Service) codeInUse(tx *store.Tx, c string, itemID, gaugeID int64) bool {
	if _, found := s.items.First(tx, func(i Item) bool { return i.Number == c && i.ID != itemID }); found {
		return true
	}
	_, found := s.gauges.First(tx, func(g Gauge) bool { return g.Tag == c && g.ID != gaugeID })
	return found
}

// move is the only place where stock changes. It refuses a negative balance
// and writes the ledger line that explains the new one.
func (s *Service) move(tx *store.Tx, item *Item, m Movement) error {
	balance := item.OnHand + m.Qty
	if balance < 0 {
		return fault.Invalid("qty", "Only %d of %s in stock.", item.OnHand, item.Number)
	}
	item.OnHand = balance
	if err := s.items.Update(tx, item); err != nil {
		return err
	}
	m.ItemID, m.Balance = item.ID, balance
	return s.movements.Insert(tx, &m)
}

// ItemRow is an item with the figures a list needs.
type ItemRow struct {
	Item
	Supplier Supplier
	OnOrder  int64 // on placed orders, not received yet
	OnDraft  int64 // on draft orders
}

// incoming adds up open order quantities per item.
func (s *Service) incoming(tx *store.Tx) (ordered, drafted map[int64]int64) {
	ordered, drafted = make(map[int64]int64), make(map[int64]int64)
	for _, l := range s.lines.List(tx, nil) {
		o, err := s.orders.Get(tx, l.OrderID)
		switch {
		case err != nil:
		case o.Open():
			ordered[l.ItemID] += l.Outstanding()
		case o.Status == OrderDraft:
			drafted[l.ItemID] += l.Qty
		}
	}
	return ordered, drafted
}

func (s *Service) itemRows(tx *store.Tx, keep func(Item) bool) []ItemRow {
	ordered, drafted := s.incoming(tx)
	items := s.items.List(tx, keep)
	out := make([]ItemRow, 0, len(items))
	for _, i := range items {
		row := ItemRow{Item: i, OnOrder: ordered[i.ID], OnDraft: drafted[i.ID]}
		row.Supplier, _ = s.suppliers.Get(tx, i.SupplierID)
		out = append(out, row)
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Number < out[b].Number })
	return out
}

// Items searches the stock. level is "", "low", "out" or "inactive"; anything
// but "inactive" leaves out items that are not in use.
func (s *Service) Items(q, category, level string) ([]ItemRow, error) {
	var out []ItemRow
	err := s.db.View(func(tx *store.Tx) error {
		out = s.itemRows(tx, func(i Item) bool {
			if i.Active == (level == "inactive") || (category != "" && i.Category != category) {
				return false
			}
			if level == "low" && i.StockText() != "Low" && i.StockText() != "Out of stock" {
				return false
			}
			if level == "out" && i.OnHand > 0 {
				return false
			}
			return has(i.Label()+" "+i.Bin+" "+i.Manufacturer+" "+i.MakerPart, q)
		})
		return nil
	})
	return out, err
}

// ItemView is everything on an item's page.
type ItemView struct {
	ItemRow
	Movements []Movement // newest first
	LedgerSum int64      // sum of all movements
	OnLoan    int64      // issued and expected back
	History   []audit.Entry
}

// Balanced reports whether the ledger explains the stock on hand.
func (v ItemView) Balanced() bool { return v.LedgerSum == v.OnHand }

// ItemByID returns an item with its ledger.
func (s *Service) ItemByID(id int64) (ItemView, error) {
	var v ItemView
	err := s.db.View(func(tx *store.Tx) error {
		if _, err := s.items.Get(tx, id); err != nil {
			return err
		}
		v.ItemRow = s.itemRows(tx, func(i Item) bool { return i.ID == id })[0]
		moves := s.movements.List(tx, func(m Movement) bool { return m.ItemID == id })
		for i := len(moves) - 1; i >= 0; i-- {
			v.LedgerSum += moves[i].Qty
			v.Movements = append(v.Movements, moves[i])
		}
		for _, x := range s.issues.List(tx, func(x Issue) bool { return x.ItemID == id && x.Open() && x.Returnable() }) {
			v.OnLoan += x.Outstanding()
		}
		v.History = s.audit.For(tx, "item", id)
		return nil
	})
	return v, err
}

func (s *Service) checkItem(tx *store.Tx, id int64, in Item) error {
	if s.codeInUse(tx, in.Number, id, 0) {
		return fault.Invalid("number", "%s is already used for another tool or gauge.", in.Number)
	}
	if in.Max > 0 && in.Max <= in.Min {
		return fault.Invalid("max", "The maximum must be above the minimum. Enter 0 if this item is not reordered.")
	}
	if in.SupplierID != 0 {
		if _, err := s.suppliers.Get(tx, in.SupplierID); err != nil {
			return fault.Invalid("supplier_id", "Choose a supplier from the list.")
		}
	}
	return nil
}

// CreateItem adds an item with its opening stock and cost.
func (s *Service) CreateItem(actor string, in Item) (int64, error) {
	in.Number = code(in.Number)
	opening := in.OnHand
	in.OnHand, in.Cost, in.Active = 0, round4(in.Cost), true
	in.Pack = max(1, in.Pack)
	err := s.db.Update(func(tx *store.Tx) error {
		if err := s.checkItem(tx, 0, in); err != nil {
			return err
		}
		if err := s.items.Insert(tx, &in); err != nil {
			return err
		}
		if opening > 0 {
			if err := s.move(tx, &in, Movement{Kind: MoveOpening, Qty: opening, UnitCost: in.Cost, By: actor}); err != nil {
				return err
			}
		}
		return s.audit.Add(tx, actor, "created", "item", in.ID, fmt.Sprintf("%s, opening stock %d", in.Label(), opening))
	})
	return in.ID, err
}

// UpdateItem changes the master data. Stock and cost only change through
// movements.
func (s *Service) UpdateItem(actor string, id int64, in Item) error {
	in.Number = code(in.Number)
	return s.db.Update(func(tx *store.Tx) error {
		i, err := s.items.Get(tx, id)
		if err != nil {
			return err
		}
		if err := s.checkItem(tx, id, in); err != nil {
			return err
		}
		if i.Active && !in.Active {
			ordered, drafted := s.incoming(tx)
			if i.OnHand > 0 || ordered[id] > 0 || drafted[id] > 0 {
				return fault.Invalid("active", "This item still has stock or open orders. Clear them before you take it out of use.")
			}
		}
		i.Number, i.Description, i.Category, i.Manufacturer = in.Number, in.Description, in.Category, in.Manufacturer
		i.MakerPart, i.Bin, i.SupplierID, i.Active = in.MakerPart, in.Bin, in.SupplierID, in.Active
		i.Min, i.Max, i.Pack = in.Min, in.Max, max(1, in.Pack)
		if err := s.items.Update(tx, &i); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "updated", "item", id, fmt.Sprintf("%s, bin %s, min %d, max %d", i.Label(), i.Bin, i.Min, i.Max))
	})
}

// CountItem books the difference between a physical count and the system.
// expected is the system quantity the person saw while counting; if stock has
// moved since, the count has to be repeated.
func (s *Service) CountItem(actor string, id, expected, counted int64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		i, err := s.items.Get(tx, id)
		if err != nil {
			return err
		}
		if i.OnHand != expected {
			return fault.Invalid("counted", "Stock moved from %d to %d while you were counting. Check the shelf and enter the count again.", expected, i.OnHand)
		}
		diff := counted - i.OnHand
		if diff != 0 && reason == "" {
			return fault.Invalid("reason", "The count differs by %+d. Give the reason.", diff)
		}
		i.CountedAt = time.Now().UTC()
		if diff == 0 {
			if err := s.items.Update(tx, &i); err != nil {
				return err
			}
			return s.audit.Add(tx, actor, "counted", "item", id, fmt.Sprintf("%d, no difference", counted))
		}
		if err := s.move(tx, &i, Movement{Kind: MoveAdjust, Qty: diff, UnitCost: i.Cost, Note: reason, By: actor}); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "counted", "item", id, fmt.Sprintf("%d, difference %+d: %s", counted, diff, reason))
	})
}

// ScrapItem removes damaged or obsolete stock from the shelf.
func (s *Service) ScrapItem(actor string, id, qty int64, reason string) error {
	if qty < 1 {
		return fault.Invalid("qty", "Enter how many pieces are scrapped.")
	}
	return s.db.Update(func(tx *store.Tx) error {
		i, err := s.items.Get(tx, id)
		if err != nil {
			return err
		}
		if err := s.move(tx, &i, Movement{Kind: MoveScrap, Qty: -qty, UnitCost: i.Cost, Note: reason, By: actor}); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "scrapped", "item", id, fmt.Sprintf("%d pieces: %s", qty, reason))
	})
}

// MovementRow is a ledger line with the item's name.
type MovementRow struct {
	Movement
	Item Item
}

// Movements searches the ledger, newest first. from <= time < to; zero times
// mean no limit.
func (s *Service) Movements(q, kind string, from, to time.Time) ([]MovementRow, error) {
	var out []MovementRow
	err := s.db.View(func(tx *store.Tx) error {
		moves := s.movements.List(tx, func(m Movement) bool {
			return (kind == "" || m.Kind == kind) && (from.IsZero() || !m.CreatedAt.Before(from)) && (to.IsZero() || m.CreatedAt.Before(to))
		})
		for i := len(moves) - 1; i >= 0; i-- {
			item, err := s.items.Get(tx, moves[i].ItemID)
			if err != nil {
				return err
			}
			if has(item.Label()+" "+moves[i].Note+" "+moves[i].By, q) {
				out = append(out, MovementRow{Movement: moves[i], Item: item})
			}
		}
		return nil
	})
	return out, err
}

// CountSheet lists items in use by bin, for walking along the shelves.
func (s *Service) CountSheet(bin string) ([]Item, error) {
	var out []Item
	err := s.db.View(func(tx *store.Tx) error {
		out = s.items.List(tx, func(i Item) bool { return i.Active && has(i.Bin, bin) })
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool {
		if out[a].Bin != out[b].Bin {
			return out[a].Bin < out[b].Bin
		}
		return out[a].Number < out[b].Number
	})
	return out, err
}
