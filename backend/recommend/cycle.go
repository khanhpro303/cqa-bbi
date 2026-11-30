package recommend

import (
	"math"
	"sort"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// Cycle statuses (layer 1.2).
const (
	CycleNotDue  = "not_due"
	CycleDueSoon = "due_soon"
	CycleOverdue = "overdue"
	CycleLapsed  = "lapsed"
)

// lapsedUrgency keeps a lapsed line slightly ahead of a line with no cycle:
// worth a mention, not a reminder.
const lapsedUrgency = 0.2

// Cycle is a customer's repurchase cycle for one product line.
type Cycle struct {
	Line   string `json:"line"`
	Orders int    `json:"orders"`
	// IntervalDays is the mean number of calendar days between orders.
	IntervalDays float64 `json:"interval_days"`
	// Variation is the gaps' coefficient of variation (0 = like clockwork).
	Variation float64 `json:"variation"`
	// AvgQty is the mean net quantity per order day.
	AvgQty    float64 `json:"avg_qty"`
	LastOrder string  `json:"last_order"`
	NextDue   string  `json:"next_due"`
	DaysSince int     `json:"days_since_last"`
	Status    string  `json:"status"`
	// Urgency in [0, 1]: 0 well before the due day, 1 when due or overdue.
	Urgency float64 `json:"urgency"`

	lastAt time.Time
}

// dayNumber counts calendar days of a "2006-01-02" day.
func dayNumber(day string) int {
	t, err := time.Parse(dateLayout, day)
	if err != nil {
		return 0
	}
	return int(t.Unix() / 86400)
}

// cyclesOf computes the cycle of every line bought on at least
// s.CycleMinOrders days, most urgent first.
func cyclesOf(stats map[string]*LineStat, s Settings, now time.Time) []Cycle {
	today := dayNumber(now.In(vnZone).Format(dateLayout))
	var out []Cycle
	for key, st := range stats {
		n := len(st.Orders)
		if n < s.CycleMinOrders || n < 2 {
			continue
		}
		first, last := dayNumber(st.Orders[0].Day), dayNumber(st.Orders[n-1].Day)
		interval := float64(last-first) / float64(n-1)
		if interval <= 0 {
			continue
		}
		var sq float64
		for i := 1; i < n; i++ {
			g := float64(dayNumber(st.Orders[i].Day)-dayNumber(st.Orders[i-1].Day)) - interval
			sq += g * g
		}
		var qty float64
		for _, o := range st.Orders {
			qty += o.Qty
		}
		since := max(today-last, 0)
		ratio := float64(since) / interval
		c := Cycle{
			Line: key, Orders: n, IntervalDays: round1(interval), Variation: round3(math.Sqrt(sq/float64(n-1)) / interval),
			AvgQty: round3(qty / float64(n)), LastOrder: st.Orders[n-1].Day, DaysSince: since,
			// The first day the line counts as overdue (since ≥ interval).
			NextDue: time.Unix(int64(last)*86400, 0).UTC().AddDate(0, 0, int(math.Ceil(interval))).Format(dateLayout),
			Status:  cycleStatus(ratio, s), Urgency: round3(cycleUrgency(ratio, s)), lastAt: st.Orders[n-1].At,
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Urgency != out[j].Urgency {
			return out[i].Urgency > out[j].Urgency
		}
		if out[i].DaysSince != out[j].DaysSince {
			return out[i].DaysSince > out[j].DaysSince
		}
		return out[i].Line < out[j].Line
	})
	return out
}

func cycleStatus(ratio float64, s Settings) string {
	switch {
	case ratio >= s.CycleLapsedRatio:
		return CycleLapsed
	case ratio >= 1:
		return CycleOverdue
	case ratio >= s.CycleDueSoonRatio:
		return CycleDueSoon
	}
	return CycleNotDue
}

// cycleUrgency rises from 0 (half the interval or the due-soon point,
// whichever is earlier) to 1 on the due day, stays 1 while overdue and
// falls to lapsedUrgency once the customer seems to have stopped.
func cycleUrgency(ratio float64, s Settings) float64 {
	if ratio >= s.CycleLapsedRatio {
		return lapsedUrgency
	}
	if ratio >= 1 {
		return 1
	}
	start := math.Min(0.5, s.CycleDueSoonRatio)
	if ratio <= start {
		return 0
	}
	return (ratio - start) / (1 - start)
}

// due reports whether the reminder stream lists the cycle.
func (c Cycle) due(s Settings) bool {
	return c.Status == CycleDueSoon || c.Status == CycleOverdue || (c.Status == CycleLapsed && s.ReminderIncludeLapsed)
}

// cycleRow is the stored form of a cycle.
func cycleRow(tenantID, runID, code string, c Cycle) models.CustomerRepurchase {
	next, _ := time.ParseInLocation(dateLayout, c.NextDue, vnZone)
	return models.CustomerRepurchase{
		TenantID: tenantID, RunID: runID, CustomerCode: code, LineKey: truncate(c.Line, 255), OrderDays: c.Orders,
		IntervalDays: c.IntervalDays, Variation: math.Min(c.Variation, 99999), AvgQty: c.AvgQty, LastOrderAt: c.lastAt,
		NextDueAt: next, Status: c.Status, Urgency: c.Urgency,
	}
}

// recentQty is the mean quantity of the line's last few orders: what the
// customer usually takes now.
func recentQty(st *LineStat) float64 {
	n := len(st.Orders)
	if n == 0 {
		return 0
	}
	from := max(n-5, 0)
	var sum float64
	for _, o := range st.Orders[from:] {
		sum += o.Qty
	}
	return sum / float64(n-from)
}

// roundQty turns an average into a quantity to pre-fill: whole units from
// one up, two decimals below (goods sold by weight or length).
func roundQty(q float64) float64 {
	if q <= 0 {
		return 0
	}
	if q >= 1 {
		return math.Round(q)
	}
	return math.Round(q*100) / 100
}

func round1(f float64) float64 { return math.Round(f*10) / 10 }

// RFM scoring (layer 1.2): each customer's recency, frequency and monetary
// value over rfmMonths (or the shorter history window), scored 1-5 by
// quintile across the tenant.
const rfmMonths = 12

// rfmWindow is the RFM window in months for the settings.
func rfmWindow(s Settings) int { return min(rfmMonths, s.HistoryMonths) }

type rfmValue struct {
	recency   int
	frequency int
	monetary  float64
}

// rfmOf measures one customer's purchases.
func rfmOf(purchases []models.CustomerPurchase, now time.Time, months int) (rfmValue, bool) {
	cut := now.AddDate(0, -months, 0)
	days := map[string]bool{}
	var last time.Time
	var v rfmValue
	for _, p := range purchases {
		if p.Quantity > 0 && p.OrderDate.After(last) {
			last = p.OrderDate
		}
		if p.OrderDate.Before(cut) {
			continue
		}
		v.monetary += p.Amount
		if p.Quantity > 0 {
			days[p.OrderDate.In(vnZone).Format(dateLayout)] = true
		}
	}
	if last.IsZero() {
		return v, false
	}
	v.frequency = len(days)
	v.recency = max(dayNumber(now.In(vnZone).Format(dateLayout))-dayNumber(last.In(vnZone).Format(dateLayout)), 0)
	return v, true
}

// quintile scores v 1-5 against the sorted values: the share of values
// strictly below it, so ties share a score.
func quintile(sorted []float64, v float64) int {
	if len(sorted) == 0 {
		return 0
	}
	rank := sort.SearchFloat64s(sorted, v)
	return min(1+rank*5/len(sorted), 5)
}

// scoreRFM fills the RFM columns of the profiles from the measured values.
func scoreRFM(profiles []models.CustomerTasteProfile, values map[string]rfmValue) {
	if len(values) == 0 {
		return
	}
	// F and M rank only customers who bought in the window: the many
	// dormant zeros would otherwise lift every one-order customer to F4-F5.
	var rs, fs, ms []float64
	for _, v := range values {
		rs = append(rs, -float64(v.recency)) // more recent scores higher
		if v.frequency > 0 {
			fs = append(fs, float64(v.frequency))
			ms = append(ms, v.monetary)
		}
	}
	sort.Float64s(rs)
	sort.Float64s(fs)
	sort.Float64s(ms)
	for i := range profiles {
		v, ok := values[profiles[i].CustomerCode]
		if !ok {
			continue
		}
		r, f, m := quintile(rs, -float64(v.recency)), quintile(fs, float64(v.frequency)), quintile(ms, v.monetary)
		if v.frequency == 0 {
			f, m = 1, 1 // nothing in the last 12 months
		}
		p := &profiles[i]
		p.RecencyDays, p.Frequency, p.Monetary = v.recency, v.frequency, math.Round(v.monetary*100)/100
		p.RFM = "R" + itoa(r) + "F" + itoa(f) + "M" + itoa(m)
		p.RFMSegment = rfmSegment(r, f)
	}
}

func itoa(n int) string { return string(rune('0' + n)) }

// rfmSegment names a customer by their recency and frequency scores.
func rfmSegment(r, f int) string {
	switch {
	case r >= 4 && f >= 4:
		return "Khách VIP"
	case r >= 3 && f >= 3:
		return "Khách trung thành"
	case r >= 4:
		return "Khách mới / ít nhập"
	case r <= 2 && f >= 3:
		return "Có nguy cơ rời bỏ"
	case r <= 2:
		return "Lâu không nhập"
	}
	return "Cần chăm sóc"
}

// CustomerCycles are the repurchase cycles of a customer's purchases since
// a date (zero = all) on the catalog's lines the caller may see (allowed nil
// = all), most urgent first.
func CustomerCycles(purchases []models.CustomerPurchase, c *Catalog, allowed func(Variant) bool, since time.Time, s Settings, now time.Time) []Cycle {
	if !since.IsZero() {
		kept := make([]models.CustomerPurchase, 0, len(purchases))
		for _, p := range purchases {
			if !p.OrderDate.Before(since) {
				kept = append(kept, p)
			}
		}
		purchases = kept
	}
	return cyclesOf(lineStats(purchases, func(sku string) string { return c.LineOfSKUFor(sku, allowed) }, s.Lambda(), now), s, now)
}
