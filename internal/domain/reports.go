package domain

import (
	"sort"
	"time"

	"zenvosoft.com/tool-crib-management-system/internal/platform/store"
)

// Dashboard is the summary for the first page.
type Dashboard struct {
	Items      int
	StockValue float64 // sum of on hand x average cost
	Low        []Suggestion
	OutOfStock int
	Overdue    []IssueRow
	OnLoan     int
	CalOverdue []Gauge
	CalSoon    []Gauge
	LateOrders []OrderRow
	Unbalanced []Item // stock that the ledger does not explain; must be empty
}

// DashboardData collects the summary.
func (s *Service) DashboardData() (Dashboard, error) {
	var d Dashboard
	err := s.db.View(func(tx *store.Tx) error {
		sums := make(map[int64]int64)
		for _, m := range s.movements.List(tx, nil) {
			sums[m.ItemID] += m.Qty
		}
		for _, i := range s.items.List(tx, nil) {
			d.StockValue += i.Value()
			if sums[i.ID] != i.OnHand {
				d.Unbalanced = append(d.Unbalanced, i)
			}
			if !i.Active {
				continue
			}
			d.Items++
			if i.OnHand == 0 {
				d.OutOfStock++
			}
		}
		d.Low = s.suggestions(tx)
		d.Overdue = s.issueRows(tx, Issue.Overdue)
		d.OnLoan = s.issues.Count(tx, func(i Issue) bool { return i.Open() && i.Returnable() })
		for _, g := range s.gauges.List(tx, nil) {
			switch g.CalText() {
			case "Overdue":
				d.CalOverdue = append(d.CalOverdue, g)
			case "Due soon":
				d.CalSoon = append(d.CalSoon, g)
			}
		}
		d.LateOrders = s.orderRows(tx, Order.Late)
		return nil
	})
	sort.SliceStable(d.Overdue, func(a, b int) bool { return d.Overdue[a].Due.Before(d.Overdue[b].Due) })
	byDue := func(list []Gauge) {
		sort.SliceStable(list, func(a, b int) bool { return list[a].CalDue.Before(list[b].CalDue) })
	}
	byDue(d.CalOverdue)
	byDue(d.CalSoon)
	return d, err
}

// Usage groupings.
const (
	ByJob     = "job"
	ByPerson  = "person"
	ByMachine = "machine"
	ByItem    = "item"
)

// UsageRow is the tool consumption of one job, person, machine or item.
type UsageRow struct {
	Name   string
	Issues int
	Issued int64
	Good   int64
	Worn   int64
	Broken int64
	Lost   int64
	Cost   float64 // sum of (issued - returned good) x average cost at issue
}

// BreakageRate is broken / (issued - returned good) x 100, or 0 when nothing
// was consumed.
func (u UsageRow) BreakageRate() float64 {
	used := u.Issued - u.Good
	if used <= 0 {
		return 0
	}
	return float64(u.Broken) / float64(used) * 100
}

// Usage sums the consumable tools issued with from <= time < to, highest cost
// first. Returns count against the issue they belong to, whenever they happen.
func (s *Service) Usage(by string, from, to time.Time) ([]UsageRow, error) {
	groups := make(map[string]*UsageRow)
	err := s.db.View(func(tx *store.Tx) error {
		for _, x := range s.issueRows(tx, func(i Issue) bool {
			return i.ItemID != 0 && !i.CreatedAt.Before(from) && i.CreatedAt.Before(to)
		}) {
			name := x.Job
			switch by {
			case ByPerson:
				name = x.Person.Name + " (" + x.Person.Badge + ")"
			case ByMachine:
				name = x.Machine
			case ByItem:
				name = x.Tool
			}
			if name == "" {
				name = "(not given)"
			}
			g := groups[name]
			if g == nil {
				g = &UsageRow{Name: name}
				groups[name] = g
			}
			g.Issues++
			g.Issued += x.Qty
			g.Good += x.Good
			g.Worn += x.Worn
			g.Broken += x.Broken
			g.Lost += x.Lost
			g.Cost += x.Cost()
		}
		return nil
	})
	out := make([]UsageRow, 0, len(groups))
	for _, g := range groups {
		out = append(out, *g)
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Cost != out[b].Cost {
			return out[a].Cost > out[b].Cost
		}
		return out[a].Name < out[b].Name
	})
	return out, err
}
