package handlers

import (
	"net/url"

	"zenvosoft.com/tool-crib-management-system/internal/domain"
	"zenvosoft.com/tool-crib-management-system/internal/platform/web"
)

type issuePage struct {
	F      *web.Form
	People []domain.Person
	Items  []domain.ItemRow
	Gauges []domain.Gauge
}

func (s *server) issuePage(f *web.Form) (issuePage, error) {
	d := issuePage{F: f}
	var err error
	if d.People, err = s.svc.People("", true); err != nil {
		return d, err
	}
	if d.Items, err = s.svc.Items("", "", ""); err != nil {
		return d, err
	}
	d.Gauges, err = s.svc.Gauges("", domain.GaugeAvailable, "")
	return d, err
}

func (s *server) issueForm(c *web.Ctx) error {
	d, err := s.issuePage(web.NewForm(map[string]string{
		"badge": c.Query("badge"), "tool": c.Query("tool"), "job": c.Query("job"), "machine": c.Query("machine"), "qty": "1",
	}))
	if err != nil {
		return err
	}
	return c.Render("issue_new", "Issue a tool", d)
}

func (s *server) issueCreate(c *web.Ctx) error {
	f := c.Form()
	in := domain.IssueInput{
		Badge:   f.Text("badge", "Badge", 40, true),
		Tool:    f.Text("tool", "Tool or gauge", 40, true),
		Qty:     f.Int("qty", "Quantity", 1, maxQty, true),
		Job:     f.Text("job", "Job", 60, false),
		Machine: f.Text("machine", "Machine", 60, false),
		Due:     f.Date("due", "Return by", false),
		Note:    f.Text("note", "Note", 300, false),
	}
	if f.OK() {
		id, _, err := s.svc.IssueTool(c.Actor(), in)
		if err == nil {
			if f.Get("then") == "another" { // same person and job, next tool
				keep := url.Values{"badge": {in.Badge}, "job": {in.Job}, "machine": {in.Machine}}
				return c.Redirect("/issue?"+keep.Encode(), "ok", "Issued. Scan the next tool.")
			}
			return c.Redirect(path("/issues/%d", id), "ok", "Issued.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d, err := s.issuePage(f)
	if err != nil {
		return err
	}
	return c.RenderInvalid("issue_new", "Issue a tool", d)
}

var issueStates = []web.Option{
	{Value: "out", Label: "To be returned"},
	{Value: "overdue", Label: "Overdue"},
	{Value: "all", Label: "All, including closed"},
}

type issueListPage struct {
	F      *web.Form
	Rows   []domain.IssueRow
	Pager  web.Pager
	States []web.Option
	Export string
}

func issueFilter(c *web.Ctx) domain.IssueFilter {
	return domain.IssueFilter{
		Q: c.Query("q"), State: c.Query("state"), PersonID: queryID(c, "person"),
		From: queryDate(c, "from"), To: dayAfter(queryDate(c, "to")),
	}
}

func (s *server) issueList(c *web.Ctx) error {
	rows, err := s.svc.Issues(issueFilter(c))
	if err != nil {
		return err
	}
	d := issueListPage{States: issueStates, Export: exportLink(c, "/issues/export.csv")}
	d.F = web.NewForm(map[string]string{"q": c.Query("q"), "state": c.Query("state"), "from": c.Query("from"), "to": c.Query("to")})
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("issues", "Returns and open issues", d)
}

func (s *server) issueExport(c *web.Ctx) error {
	rows, err := s.svc.Issues(issueFilter(c))
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, []string{
			web.IDString(r.ID), stamp(r.CreatedAt), r.Code, r.Tool, r.Person.Badge, r.Person.Name, r.Job, r.Machine,
			whole(r.Qty), whole(r.Good), whole(r.Worn), whole(r.Broken), whole(r.Lost), whole(r.Outstanding()),
			web.FormatDate(r.Due), r.StatusText(), web.FormatFloat(r.UnitCost), money(r.Cost()), r.By,
		})
	}
	return c.CSV("issues.csv", []string{
		"issue", "time_utc", "code", "tool", "badge", "person", "job", "machine",
		"issued", "good", "worn", "broken", "lost", "outstanding", "due", "status", "unit_cost", "charged", "by",
	}, out)
}

func (s *server) issueView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.IssueByID(id)
	if err != nil {
		return err
	}
	return c.Render("issue", "Issue "+web.IDString(id), v)
}

func (s *server) issueReturn(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	in := domain.ReturnInput{Note: f.Text("note", "Note", 300, false)}
	switch condition := f.Get("condition"); condition { // a gauge comes back as one piece
	case "good":
		in.Good = 1
	case "worn":
		in.Worn = 1
	case "broken":
		in.Broken = 1
	case "lost":
		in.Lost = 1
	default:
		in.Good = f.Int("good", "Good", 0, maxQty, false)
		in.Worn = f.Int("worn", "Worn", 0, maxQty, false)
		in.Broken = f.Int("broken", "Broken", 0, maxQty, false)
		in.Lost = f.Int("lost", "Lost", 0, maxQty, false)
	}
	if err := formFault(f); err != nil {
		return err
	}
	if err := s.svc.ReturnTool(c.Actor(), id, in); err != nil {
		return err
	}
	return c.Redirect(path("/issues/%d", id), "ok", "Return booked.")
}

func (s *server) issueExtend(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	due := f.Date("due", "Return by", true)
	if err := formFault(f); err != nil {
		return err
	}
	if err := s.svc.ExtendIssue(c.Actor(), id, due); err != nil {
		return err
	}
	return c.Redirect(path("/issues/%d", id), "ok", "Return date changed.")
}

type personListPage struct {
	Rows  []domain.Person
	Pager web.Pager
	Q     string
}

func (s *server) personList(c *web.Ctx) error {
	list, err := s.svc.People(c.Query("q"), false)
	if err != nil {
		return err
	}
	d := personListPage{Q: c.Query("q")}
	d.Rows, d.Pager = web.Paginate(c, list, 25)
	return c.Render("people", "People", d)
}

type personPage struct {
	domain.PersonView
	Shown []domain.IssueRow
	Pager web.Pager
}

func (s *server) personView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.PersonByID(id)
	if err != nil {
		return err
	}
	d := personPage{PersonView: v}
	d.Shown, d.Pager = web.Paginate(c, v.Issues, 25)
	return c.Render("person", v.Name, d)
}

func personForm(f *web.Form, id int64) recordForm {
	if id == 0 {
		return recordForm{F: f, Title: "Add person", Action: "/people/new", Back: "/people"}
	}
	return recordForm{F: f, Title: "Edit person", Action: path("/people/%d/edit", id), Back: path("/people/%d", id)}
}

func readPerson(f *web.Form) domain.Person {
	return domain.Person{
		Badge:      f.Text("badge", "Badge number", 40, true),
		Name:       f.Text("name", "Name", 100, true),
		Department: f.Text("department", "Department", 60, false),
		Active:     f.Bool("active"),
	}
}

func (s *server) personNew(c *web.Ctx) error {
	d := personForm(web.NewForm(map[string]string{"active": "on"}), 0)
	return c.Render("person_form", d.Title, d)
}

func (s *server) personCreate(c *web.Ctx) error {
	f := c.Form()
	in := readPerson(f)
	if f.OK() {
		id, err := s.svc.SavePerson(c.Actor(), 0, in)
		if err == nil {
			return c.Redirect(path("/people/%d", id), "ok", "Person added.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d := personForm(f, 0)
	return c.RenderInvalid("person_form", d.Title, d)
}

func (s *server) personEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	p, err := s.svc.PersonByID(id)
	if err != nil {
		return err
	}
	d := personForm(web.NewForm(map[string]string{
		"badge": p.Badge, "name": p.Name, "department": p.Department, "active": web.Checked(p.Active),
	}), id)
	return c.Render("person_form", d.Title, d)
}

func (s *server) personUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	in := readPerson(f)
	if f.OK() {
		_, err := s.svc.SavePerson(c.Actor(), id, in)
		if err == nil {
			return c.Redirect(path("/people/%d", id), "ok", "Person saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d := personForm(f, id)
	return c.RenderInvalid("person_form", d.Title, d)
}
