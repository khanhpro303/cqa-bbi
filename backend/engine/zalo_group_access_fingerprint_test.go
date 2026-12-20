package engine

import (
	"reflect"
	"strings"
	"testing"
)

// Every field of an access except StaffID is part of its fingerprint, so
// Matches and every signed or keyed use of an access judge the same fields;
// a new field must be added to the fingerprint (and its version raised) or
// to the exceptions here on purpose.
func TestZaloGroupAccessFingerprintCoversTheAccess(t *testing.T) {
	base := ZaloGroupAccess{CustomerCodes: []string{"S001", "S002"}, Allowed: true, CRMGroupID: "crm", GroupUpdatedMillis: 1700000000000, StaffID: "w1"}
	if !strings.HasPrefix(base.Fingerprint(), "v1:") || !base.Matches(base) {
		t.Fatalf("fingerprint %q", base.Fingerprint())
	}
	changed := map[string]ZaloGroupAccess{}
	with := func(name string, change func(*ZaloGroupAccess)) {
		a := base
		a.CustomerCodes = append([]string(nil), base.CustomerCodes...)
		change(&a)
		changed[name] = a
	}
	with("CustomerCodes", func(a *ZaloGroupAccess) { a.CustomerCodes = []string{"S002", "S001"} })
	with("Allowed", func(a *ZaloGroupAccess) { a.Allowed = false })
	with("Internal", func(a *ZaloGroupAccess) { a.Internal = true })
	with("Staff", func(a *ZaloGroupAccess) { a.Staff = true })
	with("CRMGroupID", func(a *ZaloGroupAccess) { a.CRMGroupID = "other" })
	with("GroupUpdatedMillis", func(a *ZaloGroupAccess) { a.GroupUpdatedMillis++ })
	fields := reflect.TypeOf(base)
	for i := range fields.NumField() {
		name := fields.Field(i).Name
		if name == "StaffID" {
			continue
		}
		a, ok := changed[name]
		if !ok {
			t.Fatalf("field %s is not covered by this test or the fingerprint", name)
		}
		if a.Fingerprint() == base.Fingerprint() || base.Matches(a) {
			t.Errorf("a change of %s kept the fingerprint", name)
		}
	}
	other := base
	other.StaffID = "w2"
	if other.Fingerprint() != base.Fingerprint() || !base.Matches(other) {
		t.Error("which staff record matched changed the fingerprint")
	}
	empty, none := base, base
	empty.CustomerCodes, none.CustomerCodes = []string{}, nil
	if empty.Fingerprint() != none.Fingerprint() {
		t.Error("an empty code list and no codes differ")
	}
}
