// Package domain holds the rules of a tool crib: consumable cutting tools kept
// by quantity, gauges tracked one by one, issues, returns and purchasing. It
// knows nothing about HTTP.
package domain

import (
	"fmt"
	"math"
	"strings"
	"time"

	"zenvosoft.com/tool-crib-management-system/internal/platform/audit"
	"zenvosoft.com/tool-crib-management-system/internal/platform/store"
)

// Gauge states.
const (
	GaugeAvailable   = "available"
	GaugeIssued      = "issued"
	GaugeCalibration = "calibration" // sent out for calibration
	GaugeQuarantine  = "quarantine"  // must not be used until it passes a calibration
	GaugeLost        = "lost"
	GaugeScrapped    = "scrapped"
)

// Stock movement kinds.
const (
	MoveOpening = "opening"
	MoveReceipt = "receipt"
	MoveIssue   = "issue"
	MoveReturn  = "return"
	MoveScrap   = "scrap"
	MoveAdjust  = "adjust"
)

// Purchase order states.
const (
	OrderDraft     = "draft"
	OrderPlaced    = "ordered"
	OrderPartial   = "partial"
	OrderReceived  = "received"
	OrderClosed    = "closed" // closed short: the rest will not come
	OrderCancelled = "cancelled"
)

// CalibrationWarning is how early a due calibration is announced.
const CalibrationWarning = 30 * 24 * time.Hour

// Item is a consumable cutting tool, stocked by quantity.
type Item struct {
	store.Meta
	Number       string    `json:"number"`
	Description  string    `json:"description"`
	Category     string    `json:"category"`
	Manufacturer string    `json:"manufacturer"`
	MakerPart    string    `json:"maker_part"`
	Bin          string    `json:"bin"`
	SupplierID   int64     `json:"supplier_id"`
	Min          int64     `json:"min"`
	Max          int64     `json:"max"` // 0 = not reordered automatically
	Pack         int64     `json:"pack"`
	Cost         float64   `json:"cost"` // weighted average cost of one piece
	OnHand       int64     `json:"on_hand"`
	CountedAt    time.Time `json:"counted_at"`
	Active       bool      `json:"active"`
}

// Label is the item number and description.
func (i Item) Label() string { return i.Number + " " + i.Description }

// Value is the stock value: on hand x average cost.
func (i Item) Value() float64 { return float64(i.OnHand) * i.Cost }

// StockText describes the stock level.
func (i Item) StockText() string {
	switch {
	case !i.Active:
		return "Not in use"
	case i.OnHand == 0:
		return "Out of stock"
	case i.Max > 0 && i.OnHand <= i.Min:
		return "Low"
	}
	return "In stock"
}

// StockKind is the badge colour.
func (i Item) StockKind() string {
	switch i.StockText() {
	case "Not in use":
		return "muted"
	case "Out of stock":
		return "bad"
	case "Low":
		return "warn"
	}
	return "good"
}

// Gauge is one individually tracked measuring instrument.
type Gauge struct {
	store.Meta
	Tag          string    `json:"tag"`
	Description  string    `json:"description"`
	Serial       string    `json:"serial"`
	Range        string    `json:"range"`
	Location     string    `json:"location"`
	IntervalDays int64     `json:"interval_days"`
	LastCal      time.Time `json:"last_cal"`
	CalDue       time.Time `json:"cal_due"` // local date; valid until the end of that day
	Status       string    `json:"status"`
	StatusNote   string    `json:"status_note"`
}

// Label is the tag and description.
func (g Gauge) Label() string { return g.Tag + " " + g.Description }

// StatusText is the status in words.
func (g Gauge) StatusText() string {
	switch g.Status {
	case GaugeAvailable:
		return "In the crib"
	case GaugeIssued:
		return "Issued"
	case GaugeCalibration:
		return "At calibration"
	case GaugeQuarantine:
		return "Quarantine"
	case GaugeLost:
		return "Lost"
	}
	return "Scrapped"
}

// StatusKind is the badge colour.
func (g Gauge) StatusKind() string {
	switch g.Status {
	case GaugeAvailable:
		return "good"
	case GaugeIssued, GaugeCalibration:
		return "info"
	case GaugeQuarantine:
		return "warn"
	case GaugeLost:
		return "bad"
	}
	return "muted"
}

// InService reports whether the gauge still needs calibration.
func (g Gauge) InService() bool { return g.Status != GaugeScrapped && g.Status != GaugeLost }

// Overdue reports whether the calibration has run out. The due date itself is
// still valid.
func (g Gauge) Overdue() bool { return g.CalDue.Before(Today()) }

// CalText describes the calibration.
func (g Gauge) CalText() string {
	switch {
	case !g.InService():
		return "Not needed"
	case g.Overdue():
		return "Overdue"
	case g.CalDue.Before(Today().Add(CalibrationWarning)):
		return "Due soon"
	}
	return "Valid"
}

// CalKind is the badge colour.
func (g Gauge) CalKind() string {
	switch g.CalText() {
	case "Overdue":
		return "bad"
	case "Due soon":
		return "warn"
	case "Valid":
		return "good"
	}
	return "muted"
}

// Calibration is one calibration result.
type Calibration struct {
	store.Meta
	GaugeID     int64     `json:"gauge_id"`
	Date        time.Time `json:"date"`
	Passed      bool      `json:"passed"`
	Certificate string    `json:"certificate"`
	Provider    string    `json:"provider"`
	NextDue     time.Time `json:"next_due"`
	Note        string    `json:"note"`
	By          string    `json:"by"`
}

// Person draws tools from the crib. People do not need a login.
type Person struct {
	store.Meta
	Badge      string `json:"badge"`
	Name       string `json:"name"`
	Department string `json:"department"`
	Active     bool   `json:"active"`
}

// Supplier sells tools.
type Supplier struct {
	store.Meta
	Name    string `json:"name"`
	Contact string `json:"contact"`
	Email   string `json:"email"`
	Phone   string `json:"phone"`
	Active  bool   `json:"active"`
}

// Issue is something handed out: a quantity of an item, or one gauge.
type Issue struct {
	store.Meta
	ItemID   int64     `json:"item_id"`  // 0 for a gauge
	GaugeID  int64     `json:"gauge_id"` // 0 for an item
	PersonID int64     `json:"person_id"`
	Job      string    `json:"job"`
	Machine  string    `json:"machine"`
	Qty      int64     `json:"qty"`
	Good     int64     `json:"good"`
	Worn     int64     `json:"worn"`
	Broken   int64     `json:"broken"`
	Lost     int64     `json:"lost"`
	UnitCost float64   `json:"unit_cost"` // average cost at the moment of issue
	Due      time.Time `json:"due"`       // local date; zero = not expected back
	ClosedAt time.Time `json:"closed_at"`
	Ref      string    `json:"ref"` // reference of the calling system, unique when set
	Note     string    `json:"note"`
	By       string    `json:"by"`
}

// Outstanding is the quantity not yet accounted for.
func (i Issue) Outstanding() int64 { return i.Qty - i.Good - i.Worn - i.Broken - i.Lost }

// Open reports whether something is still out.
func (i Issue) Open() bool { return i.Outstanding() > 0 }

// Returnable reports whether the crib expects it back.
func (i Issue) Returnable() bool { return !i.Due.IsZero() }

// Overdue reports whether it should have been returned before today.
func (i Issue) Overdue() bool { return i.Open() && i.Returnable() && i.Due.Before(Today()) }

// Cost is the consumption charged: (issued - returned good) x unit cost.
func (i Issue) Cost() float64 { return float64(i.Qty-i.Good) * i.UnitCost }

// StatusText is the status in words.
func (i Issue) StatusText() string {
	switch {
	case !i.Open():
		return "Closed"
	case i.Overdue():
		return "Overdue"
	case i.Returnable():
		return "Out"
	}
	return "Consumed"
}

// StatusKind is the badge colour.
func (i Issue) StatusKind() string {
	switch i.StatusText() {
	case "Overdue":
		return "bad"
	case "Out":
		return "info"
	}
	return "muted"
}

// Return is one hand-back against an issue.
type Return struct {
	store.Meta
	IssueID int64  `json:"issue_id"`
	Good    int64  `json:"good"`
	Worn    int64  `json:"worn"`
	Broken  int64  `json:"broken"`
	Lost    int64  `json:"lost"`
	Note    string `json:"note"`
	Ref     string `json:"ref"`
	By      string `json:"by"`
}

// Movement is one line of the stock ledger. The quantities of an item's
// movements always add up to its stock on hand.
type Movement struct {
	store.Meta
	ItemID   int64   `json:"item_id"`
	Kind     string  `json:"kind"`
	Qty      int64   `json:"qty"`     // change: positive in, negative out
	Balance  int64   `json:"balance"` // on hand afterwards
	UnitCost float64 `json:"unit_cost"`
	IssueID  int64   `json:"issue_id"`
	OrderID  int64   `json:"order_id"`
	Note     string  `json:"note"`
	By       string  `json:"by"`
}

// KindText is the movement in words.
func (m Movement) KindText() string {
	switch m.Kind {
	case MoveOpening:
		return "Opening stock"
	case MoveReceipt:
		return "Received"
	case MoveIssue:
		return "Issued"
	case MoveReturn:
		return "Returned good"
	case MoveScrap:
		return "Scrapped"
	}
	return "Count adjustment"
}

// Order is a purchase order.
type Order struct {
	store.Meta
	SupplierID int64     `json:"supplier_id"`
	Status     string    `json:"status"`
	Expected   time.Time `json:"expected"`
	PlacedAt   time.Time `json:"placed_at"`
	PlacedBy   string    `json:"placed_by"`
	ClosedAt   time.Time `json:"closed_at"`
	Note       string    `json:"note"`
}

// Number is the printed order number.
func (o Order) Number() string { return fmt.Sprintf("PO-%05d", o.ID) }

// Open reports whether goods can still arrive.
func (o Order) Open() bool { return o.Status == OrderPlaced || o.Status == OrderPartial }

// Late reports whether goods are still missing after the expected date.
func (o Order) Late() bool { return o.Open() && !o.Expected.IsZero() && o.Expected.Before(Today()) }

// StatusText is the status in words.
func (o Order) StatusText() string {
	switch o.Status {
	case OrderDraft:
		return "Draft"
	case OrderPlaced:
		return "Ordered"
	case OrderPartial:
		return "Partially received"
	case OrderReceived:
		return "Received"
	case OrderClosed:
		return "Closed short"
	}
	return "Cancelled"
}

// StatusKind is the badge colour.
func (o Order) StatusKind() string {
	switch o.Status {
	case OrderDraft, OrderPlaced:
		return "info"
	case OrderPartial:
		return "warn"
	case OrderReceived:
		return "good"
	}
	return "muted"
}

// Line is one item on a purchase order.
type Line struct {
	store.Meta
	OrderID  int64   `json:"order_id"`
	ItemID   int64   `json:"item_id"`
	Qty      int64   `json:"qty"`
	Price    float64 `json:"price"`
	Received int64   `json:"received"`
}

// Outstanding is the quantity still to come.
func (l Line) Outstanding() int64 { return max(0, l.Qty-l.Received) }

// Total is quantity x price.
func (l Line) Total() float64 { return float64(l.Qty) * l.Price }

// Service holds the tables and applies the rules.
type Service struct {
	db    *store.DB
	audit *audit.Log

	items        *store.Table[Item, *Item]
	gauges       *store.Table[Gauge, *Gauge]
	calibrations *store.Table[Calibration, *Calibration]
	people       *store.Table[Person, *Person]
	suppliers    *store.Table[Supplier, *Supplier]
	issues       *store.Table[Issue, *Issue]
	returns      *store.Table[Return, *Return]
	movements    *store.Table[Movement, *Movement]
	orders       *store.Table[Order, *Order]
	lines        *store.Table[Line, *Line]
}

// New registers the tables. Call it before the application runs.
func New(db *store.DB, log *audit.Log) *Service {
	return &Service{
		db:           db,
		audit:        log,
		items:        store.NewTable[Item](db, "items"),
		gauges:       store.NewTable[Gauge](db, "gauges"),
		calibrations: store.NewTable[Calibration](db, "calibrations"),
		people:       store.NewTable[Person](db, "people"),
		suppliers:    store.NewTable[Supplier](db, "suppliers"),
		issues:       store.NewTable[Issue](db, "issues"),
		returns:      store.NewTable[Return](db, "returns"),
		movements:    store.NewTable[Movement](db, "movements"),
		orders:       store.NewTable[Order](db, "orders"),
		lines:        store.NewTable[Line](db, "order_lines"),
	}
}

// Today is local midnight at the start of the current day.
func Today() time.Time {
	y, m, d := time.Now().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.Local)
}

// has is a case-insensitive "contains" for searches.
func has(text, q string) bool {
	return q == "" || strings.Contains(strings.ToLower(text), strings.ToLower(q))
}

// code normalises item numbers, gauge tags and badges.
func code(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }

// round4 keeps costs to four decimals, enough for low-priced inserts.
func round4(v float64) float64 { return math.Round(v*10000) / 10000 }

func day(t time.Time) string { return t.Local().Format("2 Jan 2006") }
