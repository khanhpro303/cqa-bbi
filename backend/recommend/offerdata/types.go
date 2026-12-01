// Package offerdata defines the sales-offer match data shared by the
// recommendation service and CRM campaign runner.
package offerdata

import "strings"

// NormalizeCustomerCode reduces a warehouse "CODE - Name" label or a CRM
// value to the case-insensitive code used by the match result.
func NormalizeCustomerCode(code string) string {
	code = strings.TrimSpace(code)
	if i := strings.Index(code, " - "); i > 0 {
		code = code[:i]
	}
	return strings.ToUpper(strings.TrimSpace(code))
}

type SalesOfferMatches struct {
	Product   SalesOfferProduct             `json:"product"`
	Customers map[string]SalesOfferCustomer `json:"customers"`
}

type SalesOfferProduct struct {
	SKU        string   `json:"sku,omitempty"`
	ParentCode string   `json:"parent_code,omitempty"`
	Line       string   `json:"line"`
	Brand      string   `json:"brand"`
	Groups     []string `json:"groups,omitempty"`
}

type SalesOfferCustomer struct {
	Eligible         bool                 `json:"eligible"`
	Reason           string               `json:"reason"`
	Brands           []string             `json:"brands"`
	TopProducts      []SalesOfferPurchase `json:"top_products"`
	MatchedProduct   *SalesOfferPurchase  `json:"matched_product,omitempty"`
	Similarity       *float64             `json:"similarity,omitempty"`
	PurchaseDays     int                  `json:"purchase_days"`
	LastPurchaseDate string               `json:"last_purchase_date,omitempty"`
}

type SalesOfferPurchase struct {
	Line             string   `json:"line"`
	Brand            string   `json:"brand"`
	Groups           []string `json:"groups,omitempty"`
	PurchaseDays     int      `json:"purchase_days"`
	LastPurchaseDate string   `json:"last_purchase_date"`
}
