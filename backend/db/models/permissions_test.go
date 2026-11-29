package models

import (
	"encoding/json"
	"testing"
)

func TestExpandLegacyMemberPermissions(t *testing.T) {
	out, changed := ExpandLegacyMemberPermissions(`{"channels":"r","messages":"rw","jobs":"r","settings":"rwd"}`)
	if !changed {
		t.Fatal("expected change")
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"channels": "r", "messages": "rw", "jobs": "r", "settings": "rwd",
		"crm": "r", "orders": "rw", "knowledge": "rw", "ai_agents": "rw", "logs": "rw",
		"cases": "rw", "reports": "r",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if again, changed := ExpandLegacyMemberPermissions(out); changed || again != out {
		t.Fatal("second run must be a no-op")
	}
}

func TestExpandLegacyKeepsExplicitGroups(t *testing.T) {
	out, _ := ExpandLegacyMemberPermissions(`{"messages":"r","jobs":"","settings":"r","crm":""}`)
	var got map[string]string
	_ = json.Unmarshal([]byte(out), &got)
	if got["crm"] != "" {
		t.Errorf("explicit crm must stay empty, got %q", got["crm"])
	}
	if got["knowledge"] != "r" || got["reports"] != "" || got["cases"] != "r" {
		t.Errorf("unexpected expansion: %v", got)
	}
}

func TestExpandLegacyIgnoresEmptyAndInvalid(t *testing.T) {
	for _, in := range []string{"", "{", "null", " null "} {
		if out, changed := ExpandLegacyMemberPermissions(in); changed || out != in {
			t.Errorf("%q should be untouched", in)
		}
	}
}
