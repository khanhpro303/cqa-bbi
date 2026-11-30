package recommend

import (
	"context"
	"database/sql"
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

// basketEntry is a basket line by line id.
type basketEntry struct {
	id  int32
	qty float32
}

// maxPairEntries bounds the pair map. Past it, pairs seen fewer than a
// rising floor of times are dropped (lossy counting): rare pairs may be
// undercounted, frequent ones stay exact enough to rank.
const maxPairEntries = 2_000_000

// cobuyCounter builds a sparse co-occurrence matrix over baskets (layer
// 1.3). Baskets are kept compactly so pairs are counted in a second pass
// only between lines that can reach the minimum support (a pair is never
// more frequent than either of its lines).
type cobuyCounter struct {
	maxLines    int
	idx         map[string]int32
	keys        []string
	single      []int32
	baskets     [][]basketEntry
	skipped     int
	approximate bool
}

func newCobuyCounter(maxLines int) *cobuyCounter {
	return &cobuyCounter{maxLines: maxLines, idx: map[string]int32{}}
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
	b := make([]basketEntry, len(items))
	for i, it := range items {
		b[i] = basketEntry{id: c.id(it.line), qty: float32(it.qty)}
		c.single[b[i].id]++
	}
	c.baskets = append(c.baskets, b)
}

// countPairs counts pairs of lines bought in at least minSupport baskets.
func (c *cobuyCounter) countPairs(minSupport int) map[uint64]pairAgg {
	pairs := map[uint64]pairAgg{}
	var floor int32 = 1
	ids := make([]basketEntry, 0, c.maxLines)
	for _, b := range c.baskets {
		ids = ids[:0]
		for _, e := range b {
			if int(c.single[e.id]) >= minSupport {
				ids = append(ids, e)
			}
		}
		for i := 0; i < len(ids); i++ {
			for j := i + 1; j < len(ids); j++ {
				a, bb := ids[i], ids[j]
				if a.id > bb.id {
					a, bb = bb, a
				}
				k := uint64(a.id)<<32 | uint64(bb.id)
				p := pairs[k]
				p.n++
				p.qLo += float64(a.qty)
				p.qHi += float64(bb.qty)
				pairs[k] = p
			}
		}
		if len(pairs) > maxPairEntries {
			c.approximate = true
			for k, p := range pairs {
				if p.n <= floor {
					delete(pairs, k)
				}
			}
			if len(pairs) > maxPairEntries/2 {
				floor++
			}
		}
	}
	return pairs
}

// rows turns the counts into rules A → B that pass the thresholds, the
// cobuyTopPerLine most confident per A.
func (c *cobuyCounter) rows(tenantID, runID string, s Settings) []models.RecCobuy {
	byA := map[int32][]models.RecCobuy{}
	n := float64(len(c.baskets))
	for k, p := range c.countPairs(s.CobuyMinSupport) {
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

// LoadAssoc returns the basket data of runID (the run the caller read the
// customer's history from), cached per tenant; nil when the run has none or
// is gone. Pointer and rows are read in one snapshot, so a purge running
// meanwhile cannot hand out half a run.
func LoadAssoc(ctx context.Context, gdb *gorm.DB, tenantID, runID string) (*Assoc, error) {
	if runID == "" {
		return nil, nil
	}
	assocCache.Lock()
	a := assocCache.m[tenantID]
	assocCache.Unlock()
	if a != nil && a.RunID == runID {
		return a, nil
	}
	a = &Assoc{RunID: runID, Pairs: map[string][]CobuyPair{}, Lines: map[string]LineAgg{}}
	active := ""
	err := gdb.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		cur, err := LoadActiveRun(ctx, tx, tenantID)
		if err != nil {
			return err
		}
		active = cur.RunID
		// At most cobuyTopPerLine rules per line: one read.
		var rows []models.RecCobuy
		if err := tx.Where("tenant_id = ? AND run_id = ?", tenantID, runID).Find(&rows).Error; err != nil {
			return err
		}
		for _, r := range rows {
			a.Pairs[r.LineA] = append(a.Pairs[r.LineA], CobuyPair{Line: r.LineB, PairBaskets: r.PairBaskets, Confidence: r.Confidence, Lift: r.Lift, AvgQty: r.AvgQtyB})
		}
		var lines []models.RecLineStat
		if err := tx.Where("tenant_id = ? AND run_id = ?", tenantID, runID).Find(&lines).Error; err != nil {
			return err
		}
		for _, l := range lines {
			a.Lines[l.LineKey] = LineAgg{Baskets: l.Baskets, Customers: l.Customers, AvgQty: l.AvgQty, MedianQty: l.MedianQty}
		}
		return nil
	}, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	if len(a.Pairs) == 0 && len(a.Lines) == 0 {
		return nil, nil
	}
	for _, list := range a.Pairs {
		sort.Slice(list, func(i, j int) bool { return list[i].Confidence > list[j].Confidence })
	}
	// Cache only the run readers see now; an older run is served once.
	if runID == active {
		assocCache.Lock()
		assocCache.m[tenantID] = a
		assocCache.Unlock()
	}
	return a, nil
}
