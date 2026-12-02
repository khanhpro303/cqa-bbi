package recommend

import (
	"sort"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// HistorySummary is what the bot may know about a customer's purchases.
type HistorySummary struct {
	CustomerCodes []string       `json:"customer_codes"`
	Months        int            `json:"months"`
	Orders        int            `json:"orders"`
	Quantity      float64        `json:"quantity"`
	Amount        float64        `json:"amount,omitempty"`
	FirstOrder    string         `json:"first_order,omitempty"`
	LastOrder     string         `json:"last_order,omitempty"`
	TopGroups     []GroupSummary `json:"top_groups"`
	TopLines      []LineSummary  `json:"top_lines"`
	RecentOrders  []OrderSummary `json:"recent_orders"`
}

// GroupSummary is one product group of the history.
type GroupSummary struct {
	Group    string  `json:"group"`
	Quantity float64 `json:"quantity"`
	Share    float64 `json:"share"`
	Last     string  `json:"last_order"`
}

// LineSummary is one product line of the history.
type LineSummary struct {
	Line       string  `json:"line"`
	ParentCode string  `json:"parent_code,omitempty"`
	Quantity   float64 `json:"quantity"`
	Orders     int     `json:"orders"`
	Last       string  `json:"last_order"`
	Amount     float64 `json:"amount,omitempty"`
	OnSale     bool    `json:"still_sold"`
}

// OrderSummary is one recent order day.
type OrderSummary struct {
	Date     string         `json:"date"`
	Refs     []string       `json:"order_refs,omitempty"`
	Amount   *float64       `json:"amount,omitempty"`
	Quantity float64        `json:"quantity,omitempty"`
	Items    []OrderLineSum `json:"items"`
}

// OrderLineSum is a product of a recent order.
type OrderLineSum struct {
	SKU      string   `json:"sku"`
	Name     string   `json:"name"`
	Quantity float64  `json:"quantity"`
	Amount   *float64 `json:"amount,omitempty"`
	ImageURL string   `json:"image_url,omitempty"`
}

const dateLayout = "2006-01-02"

// Summarize condenses purchases of the last months into the bot's view.
// Items of excluded groups (promotions, supplies...) are left out.
// withAmounts keeps sales values (staff only).
func Summarize(codes []string, purchases []models.CustomerPurchase, c *Catalog, months, topN, recent int, withAmounts bool, allowed func(Variant) bool, now time.Time) HistorySummary {
	out := HistorySummary{CustomerCodes: codes, Months: months, TopGroups: []GroupSummary{}, TopLines: []LineSummary{}, RecentOrders: []OrderSummary{}}
	cut := now.AddDate(0, -months, 0)
	type lineAgg struct {
		LineSummary
		days map[string]bool
	}
	lines := map[string]*lineAgg{}
	groups := map[string]*GroupSummary{}
	days := map[string]*OrderSummary{}
	dayItemIdx := map[string]map[string]int{}
	scopedLines := map[string]*Line{}
	var groupTotal float64
	for _, p := range purchases {
		if p.OrderDate.Before(cut) || p.Quantity <= 0 || c.IsExcludedSKU(p.SKU) {
			continue
		}
		key := c.LineOfSKUFor(p.SKU, allowed)
		if key == "" && allowed != nil {
			continue
		}
		line, seen := scopedLines[key]
		if !seen {
			if full := c.Line(key); full != nil {
				line = full.scoped(allowed)
			}
			scopedLines[key] = line
		}
		day := p.OrderDate.In(vnZone).Format(dateLayout)
		out.Quantity += p.Quantity
		out.Amount += p.Amount
		if out.FirstOrder == "" || day < out.FirstOrder {
			out.FirstOrder = day
		}
		if day > out.LastOrder {
			out.LastOrder = day
		}
		onSale := key != ""
		if key == "" {
			key = productLineName(p.ProductName, p.SKU)
		}
		la := lines[key]
		if la == nil {
			la = &lineAgg{LineSummary: LineSummary{Line: key, OnSale: onSale}, days: map[string]bool{}}
			if line != nil && len(line.Parents) > 0 {
				la.ParentCode = line.Parents[0]
			}
			lines[key] = la
		}
		la.Quantity += p.Quantity
		la.Amount += p.Amount
		la.days[day] = true
		if day > la.Last {
			la.Last = day
		}
		if line != nil {
			for _, g := range line.Groups {
				gs := groups[g]
				if gs == nil {
					gs = &GroupSummary{Group: g}
					groups[g] = gs
				}
				share := p.Quantity / float64(len(line.Groups))
				gs.Quantity += share
				groupTotal += share
				if day > gs.Last {
					gs.Last = day
				}
			}
		}
		o := days[day]
		if o == nil {
			o = &OrderSummary{Date: day}
			if withAmounts {
				o.Amount = new(float64)
			}
			days[day] = o
			dayItemIdx[day] = map[string]int{}
		}
		if p.OrderRef != "" && !contains(o.Refs, p.OrderRef) {
			o.Refs = append(o.Refs, p.OrderRef)
		}
		o.Quantity += p.Quantity
		if withAmounts {
			*o.Amount += p.Amount
		}
		sku := strings.TrimSpace(p.SKU)
		skuKey := strings.ToUpper(sku)
		if idx, ok := dayItemIdx[day][skuKey]; ok {
			item := &o.Items[idx]
			item.Quantity += p.Quantity
			if withAmounts {
				*item.Amount += p.Amount
			}
			if item.Name == "" {
				item.Name = p.ProductName
			}
			continue
		}
		item := OrderLineSum{SKU: sku, Name: p.ProductName, Quantity: p.Quantity}
		if withAmounts {
			amount := p.Amount
			item.Amount = &amount
		}
		if skuKey != "" {
			dayItemIdx[day][skuKey] = len(o.Items)
			if withAmounts && allowed == nil {
				item.ImageURL = c.ImageOfSKU(sku)
			}
		}
		o.Items = append(o.Items, item)
	}
	out.Orders = len(days)
	for _, la := range lines {
		la.Orders = len(la.days)
		if !withAmounts {
			la.Amount = 0
		}
		out.TopLines = append(out.TopLines, la.LineSummary)
	}
	sort.Slice(out.TopLines, func(i, j int) bool {
		a, b := out.TopLines[i], out.TopLines[j]
		if a.Orders != b.Orders {
			return a.Orders > b.Orders
		}
		if a.Quantity != b.Quantity {
			return a.Quantity > b.Quantity
		}
		return a.Line < b.Line
	})
	if len(out.TopLines) > topN {
		out.TopLines = out.TopLines[:topN]
	}
	for _, g := range groups {
		if groupTotal > 0 {
			g.Share = round3(g.Quantity / groupTotal)
		}
		g.Quantity = round3(g.Quantity)
		out.TopGroups = append(out.TopGroups, *g)
	}
	sort.Slice(out.TopGroups, func(i, j int) bool {
		if out.TopGroups[i].Quantity != out.TopGroups[j].Quantity {
			return out.TopGroups[i].Quantity > out.TopGroups[j].Quantity
		}
		return out.TopGroups[i].Group < out.TopGroups[j].Group
	})
	if len(out.TopGroups) > topN {
		out.TopGroups = out.TopGroups[:topN]
	}
	var dayKeys []string
	for d := range days {
		dayKeys = append(dayKeys, d)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(dayKeys)))
	for i, d := range dayKeys {
		if i >= recent {
			break
		}
		out.RecentOrders = append(out.RecentOrders, *days[d])
	}
	if !withAmounts {
		out.Amount = 0
	}
	return out
}

// productLineName drops the " - colour - size" tail of a sales line name
// for products no longer in the catalog.
func productLineName(name, sku string) string {
	name = strings.TrimSpace(name)
	if i := strings.Index(name, " - "); i > 0 {
		name = name[:i]
	}
	if name == "" {
		return strings.TrimSpace(sku)
	}
	return name
}
