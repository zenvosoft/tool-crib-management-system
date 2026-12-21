package handlers

import (
	"zenvosoft.com/tool-crib-management-system/internal/domain"
	"zenvosoft.com/tool-crib-management-system/internal/platform/web"
)

var gaugeStatusOptions = []web.Option{
	{Value: domain.GaugeAvailable, Label: "In the crib"},
	{Value: domain.GaugeIssued, Label: "Issued"},
	{Value: domain.GaugeCalibration, Label: "At calibration"},
	{Value: domain.GaugeQuarantine, Label: "Quarantine"},
	{Value: domain.GaugeLost, Label: "Lost"},
	{Value: domain.GaugeScrapped, Label: "Scrapped"},
}

var calOptions = []web.Option{
	{Value: "overdue", Label: "Overdue"},
	{Value: "soon", Label: "Due within 30 days"},
}

type gaugeListPage struct {
	F        *web.Form
	Rows     []domain.Gauge
	Pager    web.Pager
	Statuses []web.Option
	Cals     []web.Option
	Export   string
}

func (s *server) gaugeList(c *web.Ctx) error {
	rows, err := s.svc.Gauges(c.Query("q"), c.Query("status"), c.Query("cal"))
	if err != nil {
		return err
	}
	d := gaugeListPage{Statuses: gaugeStatusOptions, Cals: calOptions, Export: exportLink(c, "/gauges/export.csv")}
	d.F = web.NewForm(map[string]string{"q": c.Query("q"), "status": c.Query("status"), "cal": c.Query("cal")})
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("gauges", "Gauges", d)
}

func (s *server) gaugeExport(c *web.Ctx) error {
	rows, err := s.svc.Gauges(c.Query("q"), c.Query("status"), c.Query("cal"))
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(rows))
	for _, g := range rows {
		out = append(out, []string{
			g.Tag, g.Description, g.Serial, g.Range, g.Location, g.StatusText(), g.StatusNote,
			web.FormatDate(g.LastCal), web.FormatDate(g.CalDue), g.CalText(), whole(g.IntervalDays),
		})
	}
	return c.CSV("gauges.csv", []string{
		"tag", "description", "serial", "range", "location", "status", "note", "last_calibration", "calibration_due", "calibration", "interval_days",
	}, out)
}

type gaugePage struct {
	domain.GaugeView
	Moves []web.Option
}

func (s *server) gaugeView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.GaugeByID(id)
	if err != nil {
		return err
	}
	d := gaugePage{GaugeView: v}
	labels := map[string]string{
		domain.GaugeCalibration: "Send out for calibration",
		domain.GaugeQuarantine:  "Put in quarantine",
		domain.GaugeLost:        "Report as lost",
		domain.GaugeScrapped:    "Scrap for good",
	}
	for _, m := range v.Gauge.Moves() {
		d.Moves = append(d.Moves, web.Option{Value: m, Label: labels[m]})
	}
	return c.Render("gauge", v.Label(), d)
}

type gaugeFormPage struct {
	recordForm
	New bool
}

func gaugeForm(f *web.Form, id int64) gaugeFormPage {
	if id == 0 {
		return gaugeFormPage{New: true, recordForm: recordForm{F: f, Title: "Add gauge", Action: "/gauges/new", Back: "/gauges"}}
	}
	return gaugeFormPage{recordForm: recordForm{
		F: f, Title: "Edit gauge", Action: path("/gauges/%d/edit", id), Back: path("/gauges/%d", id),
	}}
}

func readGauge(f *web.Form) domain.Gauge {
	return domain.Gauge{
		Tag:          f.Text("tag", "Gauge number", 40, true),
		Description:  f.Text("description", "Description", 120, true),
		Serial:       f.Text("serial", "Serial number", 60, false),
		Range:        f.Text("range", "Range and resolution", 60, false),
		Location:     f.Text("location", "Location", 30, false),
		IntervalDays: f.Int("interval_days", "Calibration interval", 1, 3650, true),
	}
}

func (s *server) gaugeNew(c *web.Ctx) error {
	d := gaugeForm(web.NewForm(map[string]string{"interval_days": "365"}), 0)
	return c.Render("gauge_form", d.Title, d)
}

func (s *server) gaugeCreate(c *web.Ctx) error {
	f := c.Form()
	in := readGauge(f)
	in.LastCal = f.Date("last_cal", "Last calibration", false)
	in.CalDue = f.Date("cal_due", "Calibration due", true)
	if f.OK() {
		id, err := s.svc.SaveGauge(c.Actor(), 0, in)
		if err == nil {
			return c.Redirect(path("/gauges/%d", id), "ok", "Gauge added.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d := gaugeForm(f, 0)
	return c.RenderInvalid("gauge_form", d.Title, d)
}

func (s *server) gaugeEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	g, err := s.svc.GaugeByID(id)
	if err != nil {
		return err
	}
	d := gaugeForm(web.NewForm(map[string]string{
		"tag": g.Tag, "description": g.Description, "serial": g.Serial, "range": g.Range,
		"location": g.Location, "interval_days": whole(g.IntervalDays),
	}), id)
	return c.Render("gauge_form", d.Title, d)
}

func (s *server) gaugeUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	in := readGauge(f)
	if f.OK() {
		_, err := s.svc.SaveGauge(c.Actor(), id, in)
		if err == nil {
			return c.Redirect(path("/gauges/%d", id), "ok", "Gauge saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d := gaugeForm(f, id)
	return c.RenderInvalid("gauge_form", d.Title, d)
}

func (s *server) gaugeStatus(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	to := f.Choice("status", "New status", gaugeStatusOptions, true)
	reason := f.Text("reason", "Reason", 300, true)
	if err := formFault(f); err != nil {
		return err
	}
	if err := s.svc.MoveGauge(c.Actor(), id, to, reason); err != nil {
		return err
	}
	return c.Redirect(path("/gauges/%d", id), "ok", "Status changed.")
}

var resultOptions = []web.Option{
	{Value: "pass", Label: "Passed"},
	{Value: "fail", Label: "Failed"},
}

type calibrationPage struct {
	F       *web.Form
	Gauge   domain.GaugeView
	Results []web.Option
}

func (s *server) calibrationForm(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	g, err := s.svc.GaugeByID(id)
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"date": web.FormatDate(domain.Today())})
	return c.Render("calibration", "Record calibration", calibrationPage{F: f, Gauge: g, Results: resultOptions})
}

func (s *server) calibrationSave(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	in := domain.Calibration{
		GaugeID:     id,
		Date:        f.Date("date", "Calibration date", true),
		Passed:      f.Choice("result", "Result", resultOptions, true) == "pass",
		Certificate: f.Text("certificate", "Certificate number", 60, true),
		Provider:    f.Text("provider", "Calibrated by", 100, false),
		NextDue:     f.Date("next_due", "Next due", false),
		Note:        f.Text("note", "Note", 500, false),
	}
	if f.OK() {
		err := s.svc.RecordCalibration(c.Actor(), in)
		if err == nil {
			return c.Redirect(path("/gauges/%d", id), "ok", "Calibration recorded.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	g, err := s.svc.GaugeByID(id)
	if err != nil {
		return err
	}
	return c.RenderInvalid("calibration", "Record calibration", calibrationPage{F: f, Gauge: g, Results: resultOptions})
}
