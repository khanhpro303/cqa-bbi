// Package recommend suggests products for upsell, cross-sell and reorder
// reminders. Phase 1:
//
//   - Layer 1.1, nightly: each customer's taste vector is the time-decayed
//     mean of the product vectors of what they bought over the history
//     window, weight e^(-λ·Δt)·ln(1+qty).
//   - Layer 2.1, in the chat: the query vector mixes the taste vector with
//     the vector of the products in the current order (UserWeight :
//     1-UserWeight) and ranks every product line by cosine similarity.
//   - Layer 3: hard rules drop lines already in the order, bought in the last
//     few days, out of stock at the main warehouse, discontinued or unpriced,
//     and outside the caller's product scope; the rest split into an Upsell
//     stream (same kind, higher price) and an Expand stream (a product group
//     the customer buys a lot, a line they never bought).
//
// Phase 2:
//
//   - Layer 1.2, nightly: each customer's repurchase cycle per line (mean
//     days between order days, quantity per order, due/overdue/lapsed) and
//     RFM quintile scores.
//   - Layer 1.3, nightly: a pairwise co-occurrence matrix over order days of
//     the last months, kept as rules A → B with P(B|A) and lift.
//   - Layer 2.2, in the chat: a Reminder stream (lines due by the
//     customer's cycle) and a Cobuy stream (lines bought with the order's).
//   - Layer 4: a Top list scored w1·basket + w2·vector + w3·urgency +
//     w4·price (selling price stands in for margin), each item with a
//     suggested quantity and reason labels.
//
// Product vectors come from the Astra product embedding collection the
// product search already uses, copied locally by the nightly job. Sales
// history is pulled read-only from the company sales database.
package recommend

import (
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm/clause"
)

// SettingKey is the app_settings key holding a tenant's Settings as JSON.
const SettingKey = "recommend_settings"

// Settings are the tunable parameters, edited on the recommendations page.
type Settings struct {
	// HalfLifeDays sets the decay: an order this many days old weighs half
	// as much as one placed today. λ = ln 2 / HalfLifeDays.
	HalfLifeDays float64 `json:"half_life_days"`
	// HistoryMonths is how far back the nightly job reads sales history.
	HistoryMonths int `json:"history_months"`
	// UserWeight is the taste vector's share of the query vector when the
	// chat also has products; the products get 1-UserWeight.
	UserWeight float64 `json:"user_weight"`
	// Candidates is how many most similar lines layer 2.1 keeps.
	Candidates int `json:"candidates"`
	// UpsellMinSimilarity is the cosine a line needs with a product of the
	// order (or one the customer often buys) to count as the same kind.
	UpsellMinSimilarity float64 `json:"upsell_min_similarity"`
	// UpsellMinPriceUplift is how much more expensive (0.1 = 10%) an upsell
	// line must be than the product it upgrades.
	UpsellMinPriceUplift float64 `json:"upsell_min_price_uplift"`
	// UpsellRequireSameGroup keeps upsells inside the product's groups.
	UpsellRequireSameGroup bool `json:"upsell_require_same_group"`
	// RecentDays drops lines the customer bought in the last N days.
	RecentDays int `json:"recent_days"`
	// ExpandTopGroups is how many of the customer's most bought product
	// groups the Expand stream looks in.
	ExpandTopGroups int `json:"expand_top_groups"`
	// ExpandPriceTolerance widens the customer's price range in a group
	// (0.3 = 30% below their cheapest to 30% above their dearest line).
	// 0 turns the price check off.
	ExpandPriceTolerance float64 `json:"expand_price_tolerance"`
	// MaxPerStream caps each stream the tool returns.
	MaxPerStream int `json:"max_per_stream"`
	// RequireStock drops lines without orderable stock at 1.KHO-TONG.
	RequireStock bool `json:"require_stock"`
	// ExcludedGroups are product groups never recommended (promotions,
	// samples, services, supplies).
	ExcludedGroups []string `json:"excluded_groups"`

	// Layer 1.2: repurchase cycles. A line needs CycleMinOrders order days
	// to have a cycle. With r = days since the last order / mean interval,
	// the line is due soon from r ≥ CycleDueSoonRatio, overdue from r ≥ 1
	// and lapsed (the customer stopped buying it) from r ≥ CycleLapsedRatio.
	CycleMinOrders    int     `json:"cycle_min_orders"`
	CycleDueSoonRatio float64 `json:"cycle_due_soon_ratio"`
	CycleLapsedRatio  float64 `json:"cycle_lapsed_ratio"`
	// ReminderIncludeLapsed also lists lapsed lines in the reminder stream.
	ReminderIncludeLapsed bool `json:"reminder_include_lapsed"`

	// Layer 1.3: basket co-occurrence over the last CobuyMonths. A rule
	// A → B needs CobuyMinSupport shared order days, P(B|A) ≥
	// CobuyMinConfidence and lift ≥ CobuyMinLift. Order days with more than
	// CobuyMaxBasketLines lines (stock-up orders) are skipped.
	CobuyMonths         int     `json:"cobuy_months"`
	CobuyMinSupport     int     `json:"cobuy_min_support"`
	CobuyMinConfidence  float64 `json:"cobuy_min_confidence"`
	CobuyMinLift        float64 `json:"cobuy_min_lift"`
	CobuyMaxBasketLines int     `json:"cobuy_max_basket_lines"`

	// Layer 4.1: the combined list. Score = Σ weight·signal / Σ weight.
	Weights ScoreWeights `json:"weights"`
	// TopN is how many lines the combined list keeps.
	TopN int `json:"top_n"`
}

// ScoreWeights weigh the four signals of the combined list, each in [0, 1]:
// Basket = P(bought with the order's lines), Vector = taste/basket
// similarity, Urgency = how due the repurchase cycle is, Price = the line's
// selling price (higher first; the recommender has no margin data).
type ScoreWeights struct {
	Basket  float64 `json:"basket"`
	Vector  float64 `json:"vector"`
	Urgency float64 `json:"urgency"`
	Price   float64 `json:"price"`
}

func (w ScoreWeights) sum() float64 { return w.Basket + w.Vector + w.Urgency + w.Price }

// DefaultSettings are the values before a tenant changes anything.
func DefaultSettings() Settings {
	return Settings{
		HalfLifeDays:           90,
		HistoryMonths:          24,
		UserWeight:             0.4,
		Candidates:             50,
		UpsellMinSimilarity:    0.85,
		UpsellMinPriceUplift:   0.05,
		UpsellRequireSameGroup: true,
		RecentDays:             3,
		ExpandTopGroups:        3,
		ExpandPriceTolerance:   0.3,
		MaxPerStream:           5,
		RequireStock:           true,
		ExcludedGroups:         []string{"KM2603", "Sample", "Dịch Vụ", "Vật Tư", "Bán thành phẩm", "Công cụ dụng cụ"},
		CycleMinOrders:         3,
		CycleDueSoonRatio:      0.8,
		CycleLapsedRatio:       3,
		CobuyMonths:            6,
		CobuyMinSupport:        3,
		CobuyMinConfidence:     0.05,
		CobuyMinLift:           1.2,
		CobuyMaxBasketLines:    60,
		Weights:                ScoreWeights{Basket: 0.35, Vector: 0.25, Urgency: 0.3, Price: 0.1},
		TopN:                   8,
	}
}

func unit(f float64) bool { return f >= 0 && f <= 1 }

// Lambda is the decay rate per day.
func (s Settings) Lambda() float64 { return math.Ln2 / s.HalfLifeDays }

// Validate reports the first out-of-range value.
func (s Settings) Validate() error {
	switch {
	case s.HalfLifeDays < 1 || s.HalfLifeDays > 3650:
		return fmt.Errorf("half_life_days must be between 1 and 3650")
	case s.HistoryMonths < 1 || s.HistoryMonths > 60:
		return fmt.Errorf("history_months must be between 1 and 60")
	case s.UserWeight < 0 || s.UserWeight > 1:
		return fmt.Errorf("user_weight must be between 0 and 1")
	case s.Candidates < 5 || s.Candidates > 500:
		return fmt.Errorf("candidates must be between 5 and 500")
	case s.UpsellMinSimilarity < 0 || s.UpsellMinSimilarity > 1:
		return fmt.Errorf("upsell_min_similarity must be between 0 and 1")
	case s.UpsellMinPriceUplift < 0 || s.UpsellMinPriceUplift > 10:
		return fmt.Errorf("upsell_min_price_uplift must be between 0 and 10")
	case s.RecentDays < 0 || s.RecentDays > 90:
		return fmt.Errorf("recent_days must be between 0 and 90")
	case s.ExpandTopGroups < 1 || s.ExpandTopGroups > maxSegments:
		return fmt.Errorf("expand_top_groups must be between 1 and 10")
	case s.ExpandPriceTolerance < 0 || s.ExpandPriceTolerance > 5:
		return fmt.Errorf("expand_price_tolerance must be between 0 and 5")
	case s.MaxPerStream < 1 || s.MaxPerStream > 20:
		return fmt.Errorf("max_per_stream must be between 1 and 20")
	case len(s.ExcludedGroups) > 50:
		return fmt.Errorf("excluded_groups allows at most 50 groups")
	case s.CycleMinOrders < 2 || s.CycleMinOrders > 50:
		return fmt.Errorf("cycle_min_orders must be between 2 and 50")
	case s.CycleDueSoonRatio < 0.1 || s.CycleDueSoonRatio > 1:
		return fmt.Errorf("cycle_due_soon_ratio must be between 0.1 and 1")
	case s.CycleLapsedRatio < 1.1 || s.CycleLapsedRatio > 20:
		return fmt.Errorf("cycle_lapsed_ratio must be between 1.1 and 20")
	case s.CobuyMonths < 1 || s.CobuyMonths > 24:
		return fmt.Errorf("cobuy_months must be between 1 and 24")
	case s.CobuyMinSupport < 1 || s.CobuyMinSupport > 1000:
		return fmt.Errorf("cobuy_min_support must be between 1 and 1000")
	case s.CobuyMinConfidence < 0 || s.CobuyMinConfidence > 1:
		return fmt.Errorf("cobuy_min_confidence must be between 0 and 1")
	case s.CobuyMinLift < 0 || s.CobuyMinLift > 100:
		return fmt.Errorf("cobuy_min_lift must be between 0 and 100")
	case s.CobuyMaxBasketLines < 2 || s.CobuyMaxBasketLines > 300:
		return fmt.Errorf("cobuy_max_basket_lines must be between 2 and 300")
	case !unit(s.Weights.Basket) || !unit(s.Weights.Vector) || !unit(s.Weights.Urgency) || !unit(s.Weights.Price):
		return fmt.Errorf("weights must each be between 0 and 1")
	case s.Weights.sum() <= 0:
		return fmt.Errorf("at least one weight must be above 0")
	case s.TopN < 1 || s.TopN > 20:
		return fmt.Errorf("top_n must be between 1 and 20")
	}
	return nil
}

// LoadSettings returns the tenant's settings, defaults for anything unset or
// unreadable.
func LoadSettings(tenantID string) Settings {
	s := DefaultSettings()
	if db.DB == nil {
		return s
	}
	var row models.AppSetting
	if err := db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, SettingKey).First(&row).Error; err != nil || row.ValuePlain == "" {
		return s
	}
	stored := s
	if json.Unmarshal([]byte(row.ValuePlain), &stored) != nil || stored.Validate() != nil {
		return s
	}
	return stored
}

// SaveSettings validates and stores the tenant's settings.
func SaveSettings(tenantID string, s Settings) error {
	if err := s.Validate(); err != nil {
		return err
	}
	raw, _ := json.Marshal(s)
	now := time.Now()
	row := models.AppSetting{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: SettingKey, ValuePlain: string(raw), CreatedAt: now, UpdatedAt: now}
	return db.DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "setting_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value_plain", "updated_at"}),
	}).Create(&row).Error
}
