package domain

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"zenvosoft.com/tool-crib-management-system/internal/platform/audit"
	"zenvosoft.com/tool-crib-management-system/internal/platform/fault"
	"zenvosoft.com/tool-crib-management-system/internal/platform/store"
)

// IssueRow is an issue with the names a list needs.
type IssueRow struct {
	Issue
	Person Person
	Tool   string // item or gauge label
	Code   string // item number or gauge tag
}

// issueRows lists issues, newest first.
func (s *Service) issueRows(tx *store.Tx, keep func(Issue) bool) []IssueRow {
	list := s.issues.List(tx, keep)
	out := make([]IssueRow, 0, len(list))
	for n := len(list) - 1; n >= 0; n-- {
		row := IssueRow{Issue: list[n]}
		row.Person, _ = s.people.Get(tx, row.PersonID)
		if row.GaugeID != 0 {
			g, _ := s.gauges.Get(tx, row.GaugeID)
			row.Tool, row.Code = g.Label(), g.Tag
		} else {
			i, _ := s.items.Get(tx, row.ItemID)
			row.Tool, row.Code = i.Label(), i.Number
		}
		out = append(out, row)
	}
	return out
}

// IssueFilter selects issues. State is "", "out" (expected back), "overdue" or
// "all"; "" means everything with something still out or unreturned.
type IssueFilter struct {
	Q        string
	State    string
	PersonID int64
	From, To time.Time
}

// Issues searches issues, newest first; overdue ones by due date.
func (s *Service) Issues(f IssueFilter) ([]IssueRow, error) {
	var out []IssueRow
	err := s.db.View(func(tx *store.Tx) error {
		rows := s.issueRows(tx, func(i Issue) bool {
			switch f.State {
			case "":
				if !i.Open() {
					return false
				}
			case "out":
				if !i.Open() || !i.Returnable() {
					return false
				}
			case "overdue":
				if !i.Overdue() {
					return false
				}
			}
			return (f.PersonID == 0 || i.PersonID == f.PersonID) &&
				(f.From.IsZero() || !i.CreatedAt.Before(f.From)) && (f.To.IsZero() || i.CreatedAt.Before(f.To))
		})
		for _, r := range rows {
			if has(r.Tool+" "+r.Person.Badge+" "+r.Person.Name+" "+r.Job+" "+r.Machine, f.Q) {
				out = append(out, r)
			}
		}
		return nil
	})
	if f.State == "overdue" {
		sort.SliceStable(out, func(a, b int) bool { return out[a].Due.Before(out[b].Due) })
	}
	return out, err
}

// IssueView is everything on an issue's page.
type IssueView struct {
	IssueRow
	Returns []Return
	History []audit.Entry
}

// IssueByID returns an issue with its returns.
func (s *Service) IssueByID(id int64) (IssueView, error) {
	var v IssueView
	err := s.db.View(func(tx *store.Tx) error {
		if _, err := s.issues.Get(tx, id); err != nil {
			return err
		}
		v.IssueRow = s.issueRows(tx, func(i Issue) bool { return i.ID == id })[0]
		v.Returns = s.returns.List(tx, func(r Return) bool { return r.IssueID == id })
		v.History = s.audit.For(tx, "issue", id)
		return nil
	})
	return v, err
}

// IssueInput is what is entered at the counter or sent by a vending machine.
type IssueInput struct {
	Badge   string
	Tool    string // item number or gauge tag
	Qty     int64
	Job     string
	Machine string
	Due     time.Time // local date; zero for tools that are used up
	Ref     string
	Note    string
}

// IssueTool hands out a tool. When Ref was used before, the earlier issue is
// returned and nothing changes, so a caller can safely repeat a request.
func (s *Service) IssueTool(actor string, in IssueInput) (id int64, repeated bool, err error) {
	in.Badge, in.Tool = code(in.Badge), code(in.Tool)
	in.Job, in.Machine, in.Ref = strings.TrimSpace(in.Job), strings.TrimSpace(in.Machine), strings.TrimSpace(in.Ref)
	err = s.db.Update(func(tx *store.Tx) error {
		if in.Ref != "" {
			if old, found := s.issues.First(tx, func(i Issue) bool { return i.Ref == in.Ref }); found {
				id, repeated = old.ID, true
				return nil
			}
		}
		if in.Qty < 1 {
			return fault.Invalid("qty", "Enter a quantity of at least 1.")
		}
		p, found := s.people.First(tx, func(p Person) bool { return p.Badge == in.Badge })
		if !found {
			return fault.Invalid("badge", "Badge %s is not known.", in.Badge)
		}
		if !p.Active {
			return fault.Invalid("badge", "%s is no longer active.", p.Name)
		}
		if !in.Due.IsZero() && in.Due.Before(Today()) {
			return fault.Invalid("due", "The return date is in the past.")
		}
		x := Issue{PersonID: p.ID, Job: in.Job, Machine: in.Machine, Qty: in.Qty, Due: in.Due, Ref: in.Ref, Note: in.Note, By: actor}
		label := ""
		if g, isGauge := s.gauges.First(tx, func(g Gauge) bool { return g.Tag == in.Tool }); isGauge {
			if err := s.takeGauge(tx, g, in, p); err != nil {
				return err
			}
			x.GaugeID, label = g.ID, g.Label()
			if err := s.issues.Insert(tx, &x); err != nil {
				return err
			}
			if err := s.audit.Add(tx, actor, "issued", "gauge", g.ID, "to "+p.Name+", due back "+day(in.Due)); err != nil {
				return err
			}
		} else {
			item, isItem := s.items.First(tx, func(i Item) bool { return i.Number == in.Tool })
			if !isItem {
				return fault.Invalid("tool", "There is no tool or gauge with the number %s.", in.Tool)
			}
			if !item.Active {
				return fault.Invalid("tool", "%s is not in use.", item.Number)
			}
			if in.Job == "" && in.Machine == "" {
				return fault.Invalid("job", "Enter the job or the machine, so that the cost can be charged.")
			}
			x.ItemID, x.UnitCost, label = item.ID, item.Cost, item.Label()
			if err := s.issues.Insert(tx, &x); err != nil {
				return err
			}
			m := Movement{Kind: MoveIssue, Qty: -in.Qty, UnitCost: item.Cost, IssueID: x.ID, Note: "to " + p.Name, By: actor}
			if err := s.move(tx, &item, m); err != nil {
				return err
			}
		}
		id = x.ID
		return s.audit.Add(tx, actor, "issued", "issue", id, fmt.Sprintf("%d x %s to %s", x.Qty, label, p.Name))
	})
	return id, repeated, err
}

// takeGauge checks that a gauge may leave the crib and marks it issued.
func (s *Service) takeGauge(tx *store.Tx, g Gauge, in IssueInput, p Person) error {
	if in.Qty != 1 {
		return fault.Invalid("qty", "A gauge is issued one at a time.")
	}
	if g.Status != GaugeAvailable {
		return fault.Invalid("tool", "%s cannot be issued. Status: %s.", g.Tag, g.StatusText())
	}
	if g.Overdue() {
		return fault.Invalid("tool", "%s cannot be issued. Its calibration ran out on %s.", g.Tag, day(g.CalDue))
	}
	if in.Due.IsZero() {
		return fault.Invalid("due", "A gauge needs a return date.")
	}
	if in.Due.After(g.CalDue) {
		return fault.Invalid("due", "The calibration of %s runs out on %s. It has to be back by then.", g.Tag, day(g.CalDue))
	}
	g.Status, g.StatusNote = GaugeIssued, "With "+p.Name
	return s.gauges.Update(tx, &g)
}

// ReturnInput is what comes back over the counter.
type ReturnInput struct {
	Good, Worn, Broken, Lost int64
	Note                     string
	Ref                      string // from the API; makes a repeated request harmless
}

func (r ReturnInput) total() int64 { return r.Good + r.Worn + r.Broken + r.Lost }

// ReturnTool books a full or partial return. Good pieces go back into stock.
// Worn, broken and lost ones stay charged to the job. When Ref was used before
// for this issue, nothing changes, so a caller can safely repeat a request.
func (s *Service) ReturnTool(actor string, id int64, in ReturnInput) error {
	if in.Good < 0 || in.Worn < 0 || in.Broken < 0 || in.Lost < 0 || in.total() == 0 {
		return fault.Invalid("good", "Enter how many pieces came back, and in what condition.")
	}
	if in.Lost > 0 && in.Note == "" {
		return fault.Invalid("note", "Write down what happened to the lost tool.")
	}
	return s.db.Update(func(tx *store.Tx) error {
		x, err := s.issues.Get(tx, id)
		if err != nil {
			return err
		}
		if in.Ref != "" {
			if _, done := s.returns.First(tx, func(r Return) bool { return r.IssueID == id && r.Ref == in.Ref }); done {
				return nil
			}
		}
		if in.total() > x.Outstanding() {
			return fault.Invalid("good", "Only %d of this issue are still out.", x.Outstanding())
		}
		x.Good += in.Good
		x.Worn += in.Worn
		x.Broken += in.Broken
		x.Lost += in.Lost
		if !x.Open() {
			x.ClosedAt = time.Now().UTC()
		}
		if err := s.issues.Update(tx, &x); err != nil {
			return err
		}
		r := Return{IssueID: id, Good: in.Good, Worn: in.Worn, Broken: in.Broken, Lost: in.Lost, Note: in.Note, Ref: in.Ref, By: actor}
		if err := s.returns.Insert(tx, &r); err != nil {
			return err
		}
		detail := fmt.Sprintf("good %d, worn %d, broken %d, lost %d", in.Good, in.Worn, in.Broken, in.Lost)
		if x.GaugeID != 0 {
			if err := s.takeBackGauge(tx, actor, x.GaugeID, in); err != nil {
				return err
			}
		} else if in.Good > 0 {
			item, err := s.items.Get(tx, x.ItemID)
			if err != nil {
				return err
			}
			m := Movement{Kind: MoveReturn, Qty: in.Good, UnitCost: item.Cost, IssueID: id, Note: in.Note, By: actor}
			if err := s.move(tx, &item, m); err != nil {
				return err
			}
		}
		return s.audit.Add(tx, actor, "returned", "issue", id, detail)
	})
}

func (s *Service) takeBackGauge(tx *store.Tx, actor string, id int64, in ReturnInput) error {
	g, err := s.gauges.Get(tx, id)
	if err != nil {
		return err
	}
	switch {
	case in.Good > 0:
		g.Status, g.StatusNote = GaugeAvailable, ""
	case in.Lost > 0:
		g.Status, g.StatusNote = GaugeLost, in.Note
	case in.Broken > 0:
		g.Status, g.StatusNote = GaugeQuarantine, "Returned broken. "+in.Note
	default:
		g.Status, g.StatusNote = GaugeQuarantine, "Returned worn. "+in.Note
	}
	if err := s.gauges.Update(tx, &g); err != nil {
		return err
	}
	return s.audit.Add(tx, actor, "returned", "gauge", id, strings.TrimSpace(g.StatusText()+". "+g.StatusNote))
}

// ExtendIssue moves the return date, within the calibration of a gauge.
func (s *Service) ExtendIssue(actor string, id int64, due time.Time) error {
	return s.db.Update(func(tx *store.Tx) error {
		x, err := s.issues.Get(tx, id)
		if err != nil {
			return err
		}
		if !x.Open() || !x.Returnable() {
			return fault.Invalid("due", "Nothing of this issue is expected back.")
		}
		if due.Before(Today()) {
			return fault.Invalid("due", "The return date is in the past.")
		}
		if x.GaugeID != 0 {
			g, err := s.gauges.Get(tx, x.GaugeID)
			if err != nil {
				return err
			}
			if due.After(g.CalDue) {
				return fault.Invalid("due", "The calibration of %s runs out on %s. It has to be back by then.", g.Tag, day(g.CalDue))
			}
		}
		x.Due = due
		if err := s.issues.Update(tx, &x); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "return date changed", "issue", id, day(due))
	})
}

// People lists people by name.
func (s *Service) People(q string, activeOnly bool) ([]Person, error) {
	var out []Person
	err := s.db.View(func(tx *store.Tx) error {
		out = s.people.List(tx, func(p Person) bool {
			return (p.Active || !activeOnly) && has(p.Badge+" "+p.Name+" "+p.Department, q)
		})
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out, err
}

// PersonView is a person with everything they have drawn.
type PersonView struct {
	Person
	Issues  []IssueRow
	History []audit.Entry
}

// PersonByID returns a person with their issues.
func (s *Service) PersonByID(id int64) (PersonView, error) {
	var v PersonView
	err := s.db.View(func(tx *store.Tx) error {
		p, err := s.people.Get(tx, id)
		if err != nil {
			return err
		}
		v.Person = p
		v.Issues = s.issueRows(tx, func(i Issue) bool { return i.PersonID == id })
		v.History = s.audit.For(tx, "person", id)
		return nil
	})
	return v, err
}

// SavePerson adds a person (id 0) or changes one.
func (s *Service) SavePerson(actor string, id int64, in Person) (int64, error) {
	in.Badge = code(in.Badge)
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.people.First(tx, func(p Person) bool { return p.Badge == in.Badge && p.ID != id }); dup {
			return fault.Invalid("badge", "Badge %s already belongs to someone else.", in.Badge)
		}
		var p Person
		if id != 0 {
			var err error
			if p, err = s.people.Get(tx, id); err != nil {
				return err
			}
			if p.Active && !in.Active {
				if n := s.issues.Count(tx, func(i Issue) bool { return i.PersonID == id && i.Open() && i.Returnable() }); n > 0 {
					return fault.Invalid("active", "%s still has %d tool(s) to return.", p.Name, n)
				}
			}
		}
		p.Badge, p.Name, p.Department, p.Active = in.Badge, in.Name, in.Department, in.Active
		if id == 0 {
			if err := s.people.Insert(tx, &p); err != nil {
				return err
			}
			id = p.ID
			return s.audit.Add(tx, actor, "created", "person", id, p.Badge+" "+p.Name)
		}
		if err := s.people.Update(tx, &p); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "updated", "person", id, fmt.Sprintf("%s %s, active %t", p.Badge, p.Name, p.Active))
	})
	return id, err
}
