package dropship

import (
	"context"
	"strings"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// A shipment belongs to a customer by code. The codes a company knows are
// its customer list (synced from its ERP) and the codes linked to its CRM
// groups; a Zalo group is optional and only decides where notices go.

// CustomerOption is a customer the booking form can pick.
type CustomerOption struct {
	Code string `json:"code"`
	Name string `json:"name,omitempty"`
}

var errCustomerUnknown = &Fault{409, "dropship_customer_unknown"}

const customerResults = 20

// Customers finds customers by the start of their code or a part of their
// name.
func (s *Service) Customers(ctx context.Context, tenant, query string) ([]CustomerOption, error) {
	query = strings.TrimSpace(query)
	out := make([]CustomerOption, 0, customerResults)
	if query == "" || len([]rune(query)) > 50 {
		return out, nil
	}
	database := s.DB.WithContext(ctx)
	prefix, part := likePattern(query, false), likePattern(query, true)
	var cached []models.CachedCustomer
	if err := database.Select("ma", "ho_va_ten").
		Where("tenant_id = ? AND TRIM(ma) <> '' AND (ma LIKE ? OR ho_va_ten LIKE ?)", tenant, prefix, part).
		Order("ma").Limit(customerResults).Find(&cached).Error; err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	add := func(code, name string) {
		code = strings.TrimSpace(code)
		if code != "" && !seen[code] && len(out) < customerResults {
			seen[code] = true
			out = append(out, CustomerOption{Code: code, Name: strings.TrimSpace(name)})
		}
	}
	for _, customer := range cached {
		add(customer.MA, customer.HO_VA_TEN)
	}
	var groups []models.CRMGroup
	if err := database.Select("customer_code", "name").Where("tenant_id = ? AND customer_code LIKE ?", tenant, prefix).
		Order("customer_code").Limit(customerResults).Find(&groups).Error; err != nil {
		return nil, err
	}
	for _, group := range groups {
		add(group.CustomerCode, group.Name)
	}
	var links []models.CRMGroupCustomerCode
	if err := database.Select("customer_code").Where("tenant_id = ? AND customer_code LIKE ?", tenant, prefix).
		Order("customer_code").Limit(customerResults).Find(&links).Error; err != nil {
		return nil, err
	}
	for _, link := range links {
		add(link.CustomerCode, "")
	}
	return out, nil
}

// knownCustomer: the code is on the company's customer list or linked to
// one of its CRM groups. A billed booking needs one, so a typo never turns
// into a debt voucher for nobody.
func knownCustomer(database *gorm.DB, tenant, code string) (bool, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return false, nil
	}
	// Exact match, letter case included: the code goes to the ERP as typed.
	checks := []*gorm.DB{
		database.Model(&models.CRMGroup{}).Where("tenant_id = ? AND CAST(TRIM(customer_code) AS BINARY) = CAST(? AS BINARY)", tenant, code),
		database.Model(&models.CRMGroupCustomerCode{}).Where("tenant_id = ? AND CAST(TRIM(customer_code) AS BINARY) = CAST(? AS BINARY)", tenant, code),
		database.Model(&models.CachedCustomer{}).Where("tenant_id = ? AND CAST(TRIM(ma) AS BINARY) = CAST(? AS BINARY)", tenant, code),
	}
	for _, check := range checks {
		var ids []string
		if err := check.Limit(1).Pluck("id", &ids).Error; err != nil {
			return false, err
		}
		if len(ids) != 0 {
			return true, nil
		}
	}
	return false, nil
}

// customerSpelling is the company's own spelling of a customer code typed
// by hand (a chat): the code itself when a list knows it, else the one
// known code that differs only in letter case. A code no list knows, or one
// several known codes fit, is kept as typed.
func customerSpelling(database *gorm.DB, tenant, code string) (string, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return code, nil
	}
	lookups := []*gorm.DB{
		database.Model(&models.CRMGroup{}).Select("TRIM(customer_code)").Where("tenant_id = ? AND LOWER(TRIM(customer_code)) = LOWER(?)", tenant, code),
		database.Model(&models.CRMGroupCustomerCode{}).Select("TRIM(customer_code)").Where("tenant_id = ? AND LOWER(TRIM(customer_code)) = LOWER(?)", tenant, code),
		database.Model(&models.CachedCustomer{}).Select("TRIM(ma)").Where("tenant_id = ? AND LOWER(TRIM(ma)) = LOWER(?)", tenant, code),
	}
	spellings := map[string]bool{}
	for _, lookup := range lookups {
		var found []string
		if err := lookup.Limit(10).Find(&found).Error; err != nil {
			return code, err
		}
		for _, value := range found {
			if value == code {
				return code, nil
			}
			if strings.EqualFold(value, code) {
				spellings[value] = true
			}
		}
	}
	if len(spellings) == 1 {
		for value := range spellings {
			return value, nil
		}
	}
	return code, nil
}

// likePattern escapes LIKE wildcards; part matches anywhere, else a prefix.
func likePattern(value string, part bool) string {
	value = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(value)
	if part {
		return "%" + value + "%"
	}
	return value + "%"
}
