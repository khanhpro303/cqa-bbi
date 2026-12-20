package engine

import (
	"strings"
	"testing"
)

func TestIsZaloScopeWaitReply(t *testing.T) {
	for _, reply := range []string{ZaloScopeWaitMarker, "\n**" + ZaloScopeWaitMarker + "**", "`" + ZaloScopeWaitMarker + "` "} {
		if !IsZaloScopeWaitReply(reply) {
			t.Errorf("did not recognize scope wait marker in %q", reply)
		}
	}
	if IsZaloScopeWaitReply("Dạ, " + ZaloScopeWaitMarker) {
		t.Fatal("prose containing a marker must not authorize a wait message")
	}
}

func TestZaloScopeWaitMessageIsAnEditablePlainTextTemplate(t *testing.T) {
	prompt, ok := LookupTaskPrompt(PromptZaloScopeWaitMessage)
	if !ok || prompt.Kind != TaskKindMessage || prompt.AllowsCustomRules() || len(prompt.Placeholders) != 0 {
		t.Fatalf("unexpected wait message definition: %+v", prompt)
	}
	message, err := ResolveZaloScopeWaitMessage(t.Context(), "")
	if err != nil || message != prompt.Instructions || message == "" {
		t.Fatalf("default wait message = %q, %v", message, err)
	}
	if !ValidZaloScopeWaitMessageLength(strings.Repeat("🙂", 900)) || ValidZaloScopeWaitMessageLength(strings.Repeat("🙂", 901)) {
		t.Fatal("message length must count supplementary characters as two UTF-16 code units")
	}
}

func TestZaloScopeWaitGroupAllowed(t *testing.T) {
	arrival := ZaloGroupAccess{Allowed: true, CRMGroupID: "crm", CustomerCodes: []string{"KH01", "KH02"}, GroupUpdatedMillis: 1}
	with := func(change func(*ZaloGroupAccess)) ZaloGroupAccess {
		a := arrival
		a.CustomerCodes = append([]string(nil), arrival.CustomerCodes...)
		change(&a)
		return a
	}
	for _, tc := range []struct {
		name    string
		arrival *ZaloGroupAccess
		current ZaloGroupAccess
		want    bool
	}{
		{name: "group unchanged", arrival: &arrival, current: arrival, want: true},
		{name: "queued without its arrival access", current: arrival},
		{name: "unclassified now", arrival: &arrival, current: ZaloGroupAccess{}},
		{name: "relinked to another CRM record", arrival: &arrival, current: with(func(a *ZaloGroupAccess) { a.CRMGroupID = "new" })},
		{name: "codes changed on the same record", arrival: &arrival, current: with(func(a *ZaloGroupAccess) { a.CustomerCodes = []string{"KH02", "KH01"} })},
		{name: "sender became staff", arrival: &arrival, current: with(func(a *ZaloGroupAccess) { a.Staff = true })},
		{name: "staff turn", arrival: &ZaloGroupAccess{Allowed: true, Staff: true, CRMGroupID: "crm"}, current: ZaloGroupAccess{Allowed: true, Staff: true, CRMGroupID: "crm"}},
		{name: "internal group", arrival: &ZaloGroupAccess{Allowed: true, Internal: true, CRMGroupID: "crm"}, current: ZaloGroupAccess{Allowed: true, Internal: true, CRMGroupID: "crm"}},
	} {
		if got := ZaloScopeWaitGroupAllowed(tc.arrival, tc.current); got != tc.want {
			t.Errorf("%s: allowed=%t, want %t", tc.name, got, tc.want)
		}
	}
}
