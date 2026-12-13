package engine

import (
	"context"
	"fmt"

	"github.com/vietbui/chat-quality-agent/db"
)

// AddressLocator reads the province of free-text Vietnamese addresses with
// the tenant's erp_customer_location task: the same editable prompt (AI
// Engine › ERP) and model as the customer cache job. Order code uses it for
// shipping addresses.
type AddressLocator struct {
	tenantID string
	resolved TenantAIProvider
	prompt   string
	// Version fingerprints the prompt and model; a cached "unknown" answer
	// from another version is worth asking again.
	Version string
}

// NewAddressLocator fails when the task has no usable model.
func NewAddressLocator(tenantID string) (*AddressLocator, error) {
	if db.DB == nil {
		return nil, fmt.Errorf("database is not connected")
	}
	resolved, err := ResolveTaskClient(tenantID, AITaskCustomerLocation)
	if err != nil {
		return nil, err
	}
	prompt := customerLocationPrompt(tenantID)
	return &AddressLocator{tenantID: tenantID, resolved: resolved, prompt: prompt, Version: customerLocationVersion(prompt, resolved)}, nil
}

// AddressProvince is the model's decision for one address. Decided is false
// when the model gave no usable answer; Code is "" when it decided the
// address names no province.
type AddressProvince struct {
	Decided bool
	Code    string
}

// Resolve returns one decision per address, in order. Addresses left
// undecided come with an error saying why; the decided ones are still valid.
func (l *AddressLocator) Resolve(ctx context.Context, addresses []string) ([]AddressProvince, error) {
	cleaned := make([]string, len(addresses))
	for i, address := range addresses {
		cleaned[i] = UntrustedText(address)
	}
	locations, err := resolveCustomerCacheLocations(ctx, l.tenantID, l.resolved, l.prompt, cleaned)
	out := make([]AddressProvince, len(addresses))
	for i, location := range locations {
		if location.decided() {
			out[i] = AddressProvince{Decided: true, Code: location.provinceCode}
		}
	}
	if err != nil {
		return out, fmt.Errorf("read shipping address province: %w", err)
	}
	return out, nil
}
