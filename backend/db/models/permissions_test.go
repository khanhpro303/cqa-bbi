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

func TestExpandCompanyZaloPermission(t *testing.T) {
	for _, tc := range []struct {
		legacy, want string
		changed      bool
	}{
		{`{"messages":"rw"}`, `{"company_zalo":"rw","messages":"rw"}`, true},
		{`{"messages":"r"}`, `{"company_zalo":"","messages":"r"}`, true},
		{`{"jobs":"rw"}`, `{"company_zalo":"","jobs":"rw"}`, true},
		{`{"company_zalo":"","messages":"rw"}`, `{"company_zalo":"","messages":"rw"}`, false},
		{"", "", false}, {"null", "null", false}, {"{", "{", false},
	} {
		if got, changed := ExpandCompanyZaloPermission(tc.legacy); got != tc.want || changed != tc.changed {
			t.Errorf("ExpandCompanyZaloPermission(%s) = %s, %t; want %s, %t", tc.legacy, got, changed, tc.want, tc.changed)
		}
	}
}

func TestExpandDropshipPermission(t *testing.T) {
	for _, tc := range []struct {
		legacy, want string
		changed      bool
	}{
		{`{"orders":"rw"}`, `{"dropship":"rw","orders":"rw"}`, true},
		{`{"orders":"r"}`, `{"dropship":"r","orders":"r"}`, true},
		{`{"orders":"rwd"}`, `{"dropship":"rw","orders":"rwd"}`, true},
		{`{"jobs":"rw"}`, `{"dropship":"","jobs":"rw"}`, true},
		{`{"dropship":"","orders":"rw"}`, `{"dropship":"","orders":"rw"}`, false},
		{"", "", false}, {"null", "null", false}, {"{", "{", false},
	} {
		if got, changed := ExpandDropshipPermission(tc.legacy); got != tc.want || changed != tc.changed {
			t.Errorf("ExpandDropshipPermission(%s) = %s, %t; want %s, %t", tc.legacy, got, changed, tc.want, tc.changed)
		}
	}
}

func TestExpandServiceQualityPermission(t *testing.T) {
	for _, tc := range []struct {
		legacy, want string
		changed      bool
	}{
		{`{"messages":"r"}`, `{"messages":"r","service_quality":"r"}`, true},
		{`{"messages":"rwd","cases":""}`, `{"cases":"","messages":"rwd","service_quality":"rw"}`, true},
		{`{"messages":"rw","service_quality":""}`, `{"messages":"rw","service_quality":""}`, false},
		{`{"messages":"","service_quality":"rw"}`, `{"messages":"","service_quality":"rw"}`, false},
		{`{"settings":"rw"}`, `{"service_quality":"","settings":"rw"}`, true},
		{`null`, `null`, false},
	} {
		if got, changed := ExpandServiceQualityPermission(tc.legacy); got != tc.want || changed != tc.changed {
			t.Errorf("ExpandServiceQualityPermission(%s) = %s, %t; want %s, %t", tc.legacy, got, changed, tc.want, tc.changed)
		}
	}
}
