package handlers

import (
	"time"

	"zenvosoft.com/tool-crib-management-system/internal/domain"
	"zenvosoft.com/tool-crib-management-system/internal/platform/fault"
	"zenvosoft.com/tool-crib-management-system/internal/platform/web"
)

type apiItem struct {
	Number      string  `json:"number"`
	Description string  `json:"description"`
	Category    string  `json:"category"`
	Bin         string  `json:"bin"`
	OnHand      int64   `json:"on_hand"`
	Min         int64   `json:"min"`
	Max         int64   `json:"max"`
	OnOrder     int64   `json:"on_order"`
	AverageCost float64 `json:"average_cost"`
}

// apiItems lists the items in use. Filters: q, category and level (low, out).
func (s *server) apiItems(c *web.Ctx) error {
	rows, err := s.svc.Items(c.Query("q"), c.Query("category"), c.Query("level"))
	if err != nil {
		return err
	}
	out := make([]apiItem, 0, len(rows))
	for _, r := range rows {
		out = append(out, apiItem{
			Number: r.Number, Description: r.Description, Category: r.Category, Bin: r.Bin, OnHand: r.OnHand,
			Min: r.Min, Max: r.Max, OnOrder: r.OnOrder, AverageCost: r.Cost,
		})
	}
	return c.JSON(200, map[string]any{"items": out})
}

type apiGauge struct {
	Tag            string `json:"tag"`
	Description    string `json:"description"`
	Serial         string `json:"serial"`
	Status         string `json:"status"`
	CalibrationDue string `json:"calibration_due"`
	Overdue        bool   `json:"calibration_overdue"`
}

// apiGauges lists the gauges. Filters: q, status and cal (overdue, soon).
func (s *server) apiGauges(c *web.Ctx) error {
	rows, err := s.svc.Gauges(c.Query("q"), c.Query("status"), c.Query("cal"))
	if err != nil {
		return err
	}
	out := make([]apiGauge, 0, len(rows))
	for _, g := range rows {
		out = append(out, apiGauge{
			Tag: g.Tag, Description: g.Description, Serial: g.Serial, Status: g.Status,
			CalibrationDue: web.FormatDate(g.CalDue), Overdue: g.InService() && g.Overdue(),
		})
	}
	return c.JSON(200, map[string]any{"gauges": out})
}

type apiIssue struct {
	ID          int64   `json:"id"`
	Ref         string  `json:"ref,omitempty"`
	Tool        string  `json:"tool"`
	Description string  `json:"description"`
	Badge       string  `json:"badge"`
	Job         string  `json:"job"`
	Machine     string  `json:"machine"`
	Qty         int64   `json:"qty"`
	Good        int64   `json:"good"`
	Worn        int64   `json:"worn"`
	Broken      int64   `json:"broken"`
	Lost        int64   `json:"lost"`
	Outstanding int64   `json:"outstanding"`
	Due         string  `json:"due,omitempty"`
	UnitCost    float64 `json:"unit_cost"`
	IssuedAt    string  `json:"issued_at"`
}

func (s *server) sendIssue(c *web.Ctx, status int, id int64) error {
	v, err := s.svc.IssueByID(id)
	if err != nil {
		return err
	}
	return c.JSON(status, apiIssue{
		ID: v.ID, Ref: v.Ref, Tool: v.Code, Description: v.Tool, Badge: v.Person.Badge, Job: v.Job, Machine: v.Machine,
		Qty: v.Qty, Good: v.Good, Worn: v.Worn, Broken: v.Broken, Lost: v.Lost, Outstanding: v.Outstanding(),
		Due: web.FormatDate(v.Due), UnitCost: v.UnitCost, IssuedAt: stamp(v.CreatedAt),
	})
}

func (s *server) apiIssueView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return s.sendIssue(c, 200, id)
}

// tooLong guards the free texts that the web forms limit as well.
func tooLong(values ...string) bool {
	for _, v := range values {
		if len(v) > 300 {
			return true
		}
	}
	return false
}

// apiIssueCreate books an issue, e.g. from a vending machine. It answers 201
// for a new issue and 200 when the ref was already booked.
func (s *server) apiIssueCreate(c *web.Ctx) error {
	var in struct {
		Badge   string `json:"badge"`
		Tool    string `json:"tool"`
		Qty     int64  `json:"qty"`
		Job     string `json:"job"`
		Machine string `json:"machine"`
		Due     string `json:"due"`
		Ref     string `json:"ref"`
		Note    string `json:"note"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if tooLong(in.Badge, in.Tool, in.Job, in.Machine, in.Ref, in.Note) {
		return fault.Invalid("", "Texts can have at most 300 characters.")
	}
	if in.Qty > maxQty {
		return fault.Invalid("qty", "The quantity is too large.")
	}
	var due time.Time
	if in.Due != "" {
		var err error
		if due, err = time.ParseInLocation("2006-01-02", in.Due, time.Local); err != nil {
			return fault.Invalid("due", "Send due as YYYY-MM-DD.")
		}
	}
	id, repeated, err := s.svc.IssueTool(c.Actor(), domain.IssueInput{
		Badge: in.Badge, Tool: in.Tool, Qty: in.Qty, Job: in.Job, Machine: in.Machine, Due: due, Ref: in.Ref, Note: in.Note,
	})
	if err != nil {
		return err
	}
	if repeated {
		return s.sendIssue(c, 200, id)
	}
	return s.sendIssue(c, 201, id)
}

func (s *server) apiIssueReturn(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	var in struct {
		Good   int64  `json:"good"`
		Worn   int64  `json:"worn"`
		Broken int64  `json:"broken"`
		Lost   int64  `json:"lost"`
		Note   string `json:"note"`
		Ref    string `json:"ref"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if tooLong(in.Note, in.Ref) {
		return fault.Invalid("", "Texts can have at most 300 characters.")
	}
	if in.Good > maxQty || in.Worn > maxQty || in.Broken > maxQty || in.Lost > maxQty {
		return fault.Invalid("", "The quantity is too large.")
	}
	if err := s.svc.ReturnTool(c.Actor(), id, domain.ReturnInput{Good: in.Good, Worn: in.Worn, Broken: in.Broken, Lost: in.Lost, Note: in.Note, Ref: in.Ref}); err != nil {
		return err
	}
	return s.sendIssue(c, 200, id)
}
