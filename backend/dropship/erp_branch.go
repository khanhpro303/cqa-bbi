package dropship

import (
	"context"
	"encoding/json"
	"fmt"
)

func voucherFormContext(kind string) map[string]any {
	voucherType, journal := "PHIEU_CHI", "QUY"
	if kind == "receipt" {
		voucherType, journal = "PHIEU_THU", "NGAN_HANG"
	}
	return map[string]any{
		"import_enabled":     true,
		"default_LOAI_PHIEU": voucherType, "LOAI_PHIEU": voucherType,
		"default_TYPE_NH_Q": journal, "TYPE_NH_Q": journal,
	}
}

// Verify the provisioned branch against both the authenticated Cloudify
// session defaults and branch data. REST draft creation follows the
// integration account's default branch. Its contract must be verified before
// enabling the writer. The draft is read back in that branch before posting.
func (g *cloudifyVoucherGateway) verifyBranchDefault(ctx context.Context, kind string) error {
	meta, err := g.modelFields(ctx, voucherModel)
	if err != nil {
		return err
	}
	scope := g.scope
	field := meta[scope.field]
	if scope.branchID <= 0 || field.Type != "many2one" || field.Relation == "" {
		return fmt.Errorf("%w: voucher branch contract is unavailable", errVoucherUnverified)
	}
	data, err := g.client.CallKW(ctx, voucherModel, "default_get", []any{[]string{scope.field}},
		map[string]any{"context": voucherFormContext(kind)})
	if err != nil {
		return err
	}
	var defaults map[string]any
	if json.Unmarshal(data, &defaults) != nil ||
		(recordID(defaults[scope.field]) != scope.branchID && relationID(defaults[scope.field]) != scope.branchID) {
		return fmt.Errorf("%w: voucher defaults to another branch", errVoucherUnverified)
	}
	data, err = g.client.CallKW(ctx, field.Relation, "read", []any{[]int64{scope.branchID}},
		map[string]any{"fields": []string{"display_name"}})
	if err != nil {
		return err
	}
	var rows []map[string]any
	if json.Unmarshal(data, &rows) != nil || len(rows) != 1 ||
		recordID(rows[0]["id"]) != scope.branchID || exactString(rows[0]["display_name"]) != scope.Branch {
		return fmt.Errorf("%w: voucher branch does not match receivables branch", errVoucherUnverified)
	}
	return nil
}
