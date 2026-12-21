package domain

import (
	"sort"
	"time"

	"zenvosoft.com/tool-crib-management-system/internal/platform/audit"
	"zenvosoft.com/tool-crib-management-system/internal/platform/fault"
	"zenvosoft.com/tool-crib-management-system/internal/platform/store"
)

// Gauges searches the gauge register. cal is "", "overdue" or "soon". Scrapped
// gauges are listed only when that status is asked for.
func (s *Service) Gauges(q, status, cal string) ([]Gauge, error) {
	var out []Gauge
	err := s.db.View(func(tx *store.Tx) error {
		out = s.gauges.List(tx, func(g Gauge) bool {
			if (status == "" && g.Status == GaugeScrapped) || (status != "" && g.Status != status) {
				return false
			}
			if (cal == "overdue" && g.CalText() != "Overdue") || (cal == "soon" && g.CalText() != "Due soon") {
				return false
			}
			return has(g.Label()+" "+g.Serial+" "+g.Location+" "+g.Range, q)
		})
		return nil
	})
	if cal != "" {
		sort.SliceStable(out, func(a, b int) bool { return out[a].CalDue.Before(out[b].CalDue) })
	} else {
		sort.SliceStable(out, func(a, b int) bool { return out[a].Tag < out[b].Tag })
	}
	return out, err
}

// GaugeView is everything on a gauge's page.
type GaugeView struct {
	Gauge
	Calibrations []Calibration // newest first
	Holder       IssueRow      // current issue; ID 0 when it is in the crib
	Issues       []IssueRow    // newest first
	Suspect      []IssueRow    // used between the latest failed calibration and the pass before it
	History      []audit.Entry
}

// GaugeByID returns a gauge with its calibrations and use.
func (s *Service) GaugeByID(id int64) (GaugeView, error) {
	var v GaugeView
	err := s.db.View(func(tx *store.Tx) error {
		g, err := s.gauges.Get(tx, id)
		if err != nil {
			return err
		}
		v.Gauge = g
		cals := s.calibrations.List(tx, func(c Calibration) bool { return c.GaugeID == id })
		sort.SliceStable(cals, func(a, b int) bool { return cals[a].Date.Before(cals[b].Date) })
		for i := len(cals) - 1; i >= 0; i-- {
			v.Calibrations = append(v.Calibrations, cals[i])
		}
		v.Issues = s.issueRows(tx, func(i Issue) bool { return i.GaugeID == id })
		for _, i := range v.Issues {
			if i.Open() {
				v.Holder = i
			}
		}
		v.Suspect = suspectUse(v.Calibrations, v.Issues)
		v.History = s.audit.For(tx, "gauge", id)
		return nil
	})
	return v, err
}

// suspectUse lists the issues whose measurements are in doubt: everything
// between the latest failed calibration and the pass before it. The list stays
// after the gauge has passed again, because the parts are still in doubt.
// cals must be newest first.
func suspectUse(cals []Calibration, issues []IssueRow) []IssueRow {
	var failed Calibration
	var since time.Time
	for _, c := range cals {
		if !c.Passed && failed.ID == 0 {
			failed = c
		} else if c.Passed && failed.ID != 0 {
			since = c.Date
			break
		}
	}
	if failed.ID == 0 {
		return nil
	}
	var out []IssueRow
	for _, i := range issues {
		if !i.CreatedAt.Before(since) && i.CreatedAt.Before(failed.CreatedAt) {
			out = append(out, i)
		}
	}
	return out
}

// SaveGauge adds a gauge (id 0) or changes its master data. Calibration dates
// of an existing gauge only change by recording a calibration.
func (s *Service) SaveGauge(actor string, id int64, in Gauge) (int64, error) {
	in.Tag = code(in.Tag)
	err := s.db.Update(func(tx *store.Tx) error {
		if s.codeInUse(tx, in.Tag, 0, id) {
			return fault.Invalid("tag", "%s is already used for another tool or gauge.", in.Tag)
		}
		if id == 0 {
			if in.CalDue.IsZero() {
				return fault.Invalid("cal_due", "Enter the date until which the calibration is valid.")
			}
			if in.LastCal.After(time.Now()) {
				return fault.Invalid("last_cal", "The last calibration cannot be in the future.")
			}
			if !in.LastCal.IsZero() && in.CalDue.Before(in.LastCal) {
				return fault.Invalid("cal_due", "The due date is before the last calibration.")
			}
			in.Status, in.StatusNote = GaugeAvailable, ""
			if err := s.gauges.Insert(tx, &in); err != nil {
				return err
			}
			id = in.ID
			return s.audit.Add(tx, actor, "created", "gauge", id, in.Label()+", calibration due "+day(in.CalDue))
		}
		g, err := s.gauges.Get(tx, id)
		if err != nil {
			return err
		}
		g.Tag, g.Description, g.Serial, g.Range = in.Tag, in.Description, in.Serial, in.Range
		g.Location, g.IntervalDays = in.Location, in.IntervalDays
		if err := s.gauges.Update(tx, &g); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "updated", "gauge", id, g.Label())
	})
	return id, err
}

// gaugeMoves lists the manual status changes that are allowed. Issue, return
// and calibration results have their own functions.
var gaugeMoves = map[string][]string{
	GaugeAvailable:   {GaugeCalibration, GaugeQuarantine, GaugeLost, GaugeScrapped},
	GaugeCalibration: {GaugeQuarantine, GaugeLost, GaugeScrapped},
	GaugeQuarantine:  {GaugeCalibration, GaugeLost, GaugeScrapped},
	GaugeLost:        {GaugeQuarantine, GaugeScrapped}, // found again: check it before use
}

// Moves returns the status changes a person can make by hand.
func (g Gauge) Moves() []string { return gaugeMoves[g.Status] }

// MoveGauge changes the status by hand, with a reason.
func (s *Service) MoveGauge(actor string, id int64, to, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		g, err := s.gauges.Get(tx, id)
		if err != nil {
			return err
		}
		allowed := false
		for _, x := range g.Moves() {
			allowed = allowed || x == to
		}
		if !allowed {
			return fault.Invalid("status", "A gauge with the status %q cannot be changed that way.", g.StatusText())
		}
		g.Status, g.StatusNote = to, reason
		if err := s.gauges.Update(tx, &g); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "status changed", "gauge", id, g.StatusText()+": "+reason)
	})
}

// RecordCalibration stores a result. A pass makes the gauge available until
// the next due date; a fail puts it in quarantine.
func (s *Service) RecordCalibration(actor string, in Calibration) error {
	if in.Date.After(time.Now()) {
		return fault.Invalid("date", "The calibration date cannot be in the future.")
	}
	return s.db.Update(func(tx *store.Tx) error {
		g, err := s.gauges.Get(tx, in.GaugeID)
		if err != nil {
			return err
		}
		switch g.Status {
		case GaugeIssued:
			return fault.Invalid("", "Return the gauge to the crib before you record a calibration.")
		case GaugeLost, GaugeScrapped:
			return fault.Invalid("", "This gauge is %s.", g.Status)
		}
		if in.Date.Before(g.LastCal) {
			return fault.Invalid("date", "A calibration of %s is already on file.", day(g.LastCal))
		}
		detail := "failed, certificate " + in.Certificate
		if in.Passed {
			if in.NextDue.IsZero() {
				if g.IntervalDays == 0 {
					return fault.Invalid("next_due", "This gauge has no calibration interval. Enter the next due date.")
				}
				in.NextDue = in.Date.AddDate(0, 0, int(g.IntervalDays))
			}
			if !in.NextDue.After(in.Date) {
				return fault.Invalid("next_due", "The next due date must be after the calibration date.")
			}
			g.CalDue, g.Status, g.StatusNote = in.NextDue, GaugeAvailable, ""
			detail = "passed, certificate " + in.Certificate + ", next due " + day(in.NextDue)
		} else {
			in.NextDue = time.Time{}
			g.Status, g.StatusNote = GaugeQuarantine, "Failed calibration on "+day(in.Date)
		}
		g.LastCal, in.By = in.Date, actor
		if err := s.calibrations.Insert(tx, &in); err != nil {
			return err
		}
		if err := s.gauges.Update(tx, &g); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "calibrated", "gauge", g.ID, detail)
	})
}
