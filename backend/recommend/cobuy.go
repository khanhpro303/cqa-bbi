package recommend

import (
	"context"
	"sort"
	"sync"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// cobuyTopPerLine caps the rules kept for each line A.
const cobuyTopPerLine = 20

// basketItem is one line of a basket (a customer's order day).
type basketItem struct {
	line string
	qty  float64
}

type pairAgg struct {
	n        int32
	qLo, qHi float64 // quantities of the lower and higher line id
}

// cobuyCounter counts lines and line pairs over baskets (layer 1.3): a
// sparse co-occurrence matrix keyed by line ids.
type cobuyCounter struct {
	maxLines int
	idx      map[string]int32
	keys     []string
	single   []int32
	pairs    map[uint64]pairAgg
	baskets  int
	skipped  int
}

func newCobuyCounter(maxLines int) *cobuyCounter {
	return &cobuyCounter{maxLines: maxLines, idx: map[string]int32{}, pairs: map[uint64]pairAgg{}}
}

func (c *cobuyCounter) id(line string) int32 {
	if i, ok := c.idx[line]; ok {
		return i
	}
	i := int32(len(c.keys))
	c.idx[line] = i
	c.keys = append(c.keys, line)
	c.single = append(c.single, 0)
	return i
}

// add counts one basket; its lines must be distinct.
func (c *cobuyCounter) add(items []basketItem) {
	if len(items) == 0 {
		return
	}
	if len(items) > c.maxLines {
		c.skipped++
		return
	}
	c.baskets++
	ids := make([]int32, len(items))
	for i, it := range items {
		ids[i] = c.id(it.line)
		c.single[ids[i]]++
	}
	for i := 0; i < len(ids); i++ {
		for j := i + 1; j < len(ids); j++ {
			a, b, qa, qb := ids[i], ids[j], items[i].qty, items[j].qty
			if a > b {
				a, b, qa, qb = b, a, qb, qa
			}
			k := uint64(a)<<32 | uint64(b)
			p := c.pairs[k]
			p.n++
			p.qLo += qa
			p.qHi += qb
			c.pairs[k] = p
		}
	}
}

// rows turns the counts into rules A → B that pass the thresholds, the
// cobuyTopPerLine most confident per A.
func (c *cobuyCounter) rows(tenantID, runID string, s Settings) []models.RecCobuy {
	byA := map[int32][]models.RecCobuy{}
	n := float64(c.baskets)
	for k, p := range c.pairs {
		if int(p.n) < s.CobuyMinSupport {
			continue
		}
		lo, hi := int32(k>>32), int32(k&0xffffffff)
		for _, d := range [2]struct {
			a, b int32
			qb   float64
		}{{lo, hi, p.qHi}, {hi, lo, p.qLo}} {
			sa, sb := float64(c.single[d.a]), float64(c.single[d.b])
			conf := float64(p.n) / sa
			lift := float64(p.n) * n / (sa * sb)
			if conf < s.CobuyMinConfidence || lift < s.CobuyMinLift {
				continue
			}
			byA[d.a] = append(byA[d.a], models.RecCobuy{
				TenantID: tenantID, RunID: runID, LineA: truncate(c.keys[d.a], 255), LineB: truncate(c.keys[d.b], 255),
				PairBaskets: int(p.n), ABaskets: int(sa), BBaskets: int(sb),
				Confidence: round4(conf), Lift: round3(lift), AvgQtyB: round3(d.qb / float64(p.n)),
			})
		}
	}
	var out []models.RecCobuy
	for _, list := range byA {
		sort.Slice(list, func(i, j int) bool {
			if list[i].Confidence != list[j].Confidence {
				return list[i].Confidence > list[j].Confidence
			}
			if list[i].Lift != list[j].Lift {
				return list[i].Lift > list[j].Lift
			}
			return list[i].LineB < list[j].LineB
		})
		if len(list) > cobuyTopPerLine {
			list = list[:cobuyTopPerLine]
		}
		out = append(out, list...)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].LineA != out[j].LineA {
			return out[i].LineA < out[j].LineA
		}
		return out[i].Confidence > out[j].Confidence
	})
	return out
}

func round4(f float64) float64 { return float64(int64(f*10000+0.5)) / 10000 }

// lineAggregator collects how each line sells across customers.
type lineAggregator struct {
	baskets   map[string]int
	customers map[string]int
	qty       map[string][]float64
}

func newLineAggregator() *lineAggregator {
	return &lineAggregator{baskets: map[string]int{}, customers: map[string]int{}, qty: map[string][]float64{}}
}

func (a *lineAggregator) add(st *LineStat) {
	a.customers[st.Key]++
	for _, o := range st.Orders {
		a.baskets[st.Key]++
		a.qty[st.Key] = append(a.qty[st.Key], o.Qty)
	}
}

func (a *lineAggregator) rows(tenantID, runID string) []models.RecLineStat {
	out := make([]models.RecLineStat, 0, len(a.baskets))
	for key, n := range a.baskets {
		q := a.qty[key]
		sort.Float64s(q)
		var sum float64
		for _, v := range q {
			sum += v
		}
		med := q[len(q)/2]
		if len(q)%2 == 0 {
			med = (q[len(q)/2-1] + q[len(q)/2]) / 2
		}
		out = append(out, models.RecLineStat{TenantID: tenantID, RunID: runID, LineKey: truncate(key, 255), Baskets: n,
			Customers: a.customers[key], AvgQty: round3(sum / float64(len(q))), MedianQty: round3(med)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LineKey < out[j].LineKey })
	return out
}

// CobuyPair is a rule "bought with A → also B" as the request reads it.
type CobuyPair struct {
	Line        string  `json:"line"`
	PairBaskets int     `json:"pair_baskets"`
	Confidence  float64 `json:"confidence"`
	Lift        float64 `json:"lift"`
	AvgQty      float64 `json:"avg_qty"`
}

// LineAgg is a line's sales across all customers.
type LineAgg struct {
	Baskets   int     `json:"baskets"`
	Customers int     `json:"customers"`
	AvgQty    float64 `json:"avg_qty"`
	MedianQty float64 `json:"median_qty"`
}

// Assoc is the nightly basket data of one run: co-occurrence rules by line
// A and per-line sales.
type Assoc struct {
	RunID string
	Pairs map[string][]CobuyPair
	Lines map[string]LineAgg
}

var assocCache = struct {
	sync.Mutex
	m map[string]*Assoc
}{m: map[string]*Assoc{}}

// LoadAssoc returns the basket data of the tenant's run in use, cached until
// a refresh publishes another run; nil when there is none.
func LoadAssoc(ctx context.Context, gdb *gorm.DB, tenantID string) (*Assoc, error) {
	run, err := LoadActiveRun(ctx, gdb, tenantID)
	if err != nil {
		return nil, err
	}
	if run.RunID == "" {
		return nil, nil
	}
	assocCache.Lock()
	a := assocCache.m[tenantID]
	assocCache.Unlock()
	if a != nil && a.RunID == run.RunID {
		return a, nil
	}
	a = &Assoc{RunID: run.RunID, Pairs: map[string][]CobuyPair{}, Lines: map[string]LineAgg{}}
	var lastID uint64
	for {
		var rows []models.RecCobuy
		if err := gdb.WithContext(ctx).Where("tenant_id = ? AND run_id = ? AND id > ?", tenantID, run.RunID, lastID).Order("id").Limit(5000).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			a.Pairs[r.LineA] = append(a.Pairs[r.LineA], CobuyPair{Line: r.LineB, PairBaskets: r.PairBaskets, Confidence: r.Confidence, Lift: r.Lift, AvgQty: r.AvgQtyB})
			lastID = r.ID
		}
		if len(rows) < 5000 {
			break
		}
	}
	var lines []models.RecLineStat
	if err := gdb.WithContext(ctx).Where("tenant_id = ? AND run_id = ?", tenantID, run.RunID).Find(&lines).Error; err != nil {
		return nil, err
	}
	for _, l := range lines {
		a.Lines[l.LineKey] = LineAgg{Baskets: l.Baskets, Customers: l.Customers, AvgQty: l.AvgQty, MedianQty: l.MedianQty}
	}
	assocCache.Lock()
	assocCache.m[tenantID] = a
	assocCache.Unlock()
	return a, nil
}
