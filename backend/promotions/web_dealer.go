package promotions

import (
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

func NewWebDealer(store *gorm.DB, source Source, tenantID string) *Service {
	service := New(store, source).ForTenant(tenantID)
	service.webDealer = true
	return service
}

func (s *Service) snapshotQuery(query *gorm.DB) *gorm.DB {
	if s.webDealer {
		return query.Table((models.WebDealerPromotionSync{}).TableName())
	}
	return query
}

func countIncompleteWebDealerPrograms(programs []Program) int {
	count := 0
	for _, program := range programs {
		if program.SourceStatus == "incomplete" {
			count++
		}
	}
	return count
}

func selectWebDealerPrograms(programs []Program, request LookupRequest, now time.Time, current bool) []Program {
	code, search := normalizedCode(request.CustomerCode), searchText(request.Search)
	quantities := itemQuantities(request.Items)
	visible := make([]Program, 0, len(programs))
	if code == "" && !request.IncludeUpcoming && !(request.IncludeActiveCatalog && current) {
		return visible
	}
	for _, program := range programs {
		if program.Audience == nil || len(program.Conditions) == 0 || program.SourceStatus != "active" ||
			(!program.EndsAt.IsZero() && now.After(program.EndsAt)) || (!request.IncludeUpcoming && now.Before(program.StartsAt)) {
			continue
		}
		if code != "" && !program.Audience.AllCustomers && !containsCode(program.Audience.CustomerCodes, code) {
			continue
		}
		program.Source = SourceWebDealer
		if !programMatches(program, search) {
			continue
		}
		if code != "" {
			program.Audience = nil
		} else {
			program.AudienceUnmapped = !program.Audience.AllCustomers && len(program.Audience.CustomerCodes) == 0
		}
		if current && !now.Before(program.StartsAt) && (quantities != nil || request.SubtotalVND != nil) {
			program.Conditions = evaluateWebDealer(program, quantities, request.SubtotalVND)
		}
		visible = append(visible, program)
	}
	return visible
}

// Estimate thresholds for a single program. The Web Dealer cart determines
// final allocation, stacking and eligibility after the dealer selects rewards.
func evaluateWebDealer(program Program, quantities map[string]int, subtotal *int64) []Condition {
	conditions := append([]Condition(nil), program.Conditions...)
	bestInvoice := -1
	if program.Scope == "invoice" && subtotal != nil {
		for i, condition := range conditions {
			if float64(*subtotal) >= condition.MinInvoiceAmount &&
				(bestInvoice < 0 || condition.MinInvoiceAmount > conditions[bestInvoice].MinInvoiceAmount) {
				bestInvoice = i
			}
		}
	}
	for i, condition := range conditions {
		switch program.Scope {
		case "invoice":
			if subtotal != nil {
				markWebDealerThreshold(&condition, i == bestInvoice, 1)
			}
		case "product":
			if quantities == nil || condition.BuyQuantity <= 0 {
				continue
			}
			sets, missing := webDealerBuySets(condition, quantities)
			condition.MissingQuantity = &missing
			rewards := 1
			if program.MultiplyGiftQuantity {
				rewards = sets
			}
			markWebDealerThreshold(&condition, sets > 0, rewards)
		case "product_combo":
			if quantities != nil && len(condition.BuySlots) > 0 {
				markWebDealerThreshold(&condition, webDealerMatchesCombo(condition.BuySlots, quantities), 1)
			}
		}
		conditions[i] = condition
	}
	return conditions
}

func markWebDealerThreshold(condition *Condition, reached bool, giftSets int) {
	condition.ThresholdMet = &reached
	if reached && condition.RequiresConfirmation {
		return
	}
	condition.Eligible = &reached
	if reached && condition.GiftQuantity > 0 {
		quantity := condition.GiftQuantity * giftSets
		condition.EarnedGiftQuantity = &quantity
	}
}

func webDealerBuySets(condition Condition, quantities map[string]int) (sets, missing int) {
	threshold := condition.BuyQuantity
	var total, most int
	for _, sku := range condition.BuySKUs {
		qty := quantities[sku]
		total += qty
		most = max(most, qty)
		sets += qty / threshold
	}
	if condition.BuyQuantityPooled {
		return total / threshold, max(0, threshold-total)
	}
	return sets, max(0, threshold-most)
}

func webDealerMatchesCombo(slots [][]string, quantities map[string]int) bool {
	// A variable product can overlap another slot. Match individual purchased
	// units to slots and move existing matches when another assignment fits.
	type unit struct {
		sku   string
		index int
	}
	assigned := map[unit]int{}
	var match func(int, map[unit]bool) bool
	match = func(slot int, seen map[unit]bool) bool {
		for _, sku := range slots[slot] {
			for i := 0; i < min(len(slots), quantities[sku]); i++ {
				key := unit{sku, i}
				if seen[key] {
					continue
				}
				seen[key] = true
				previous, taken := assigned[key]
				if !taken || match(previous, seen) {
					assigned[key] = slot
					return true
				}
			}
		}
		return false
	}
	for i := range slots {
		if !match(i, map[unit]bool{}) {
			return false
		}
	}
	return true
}
