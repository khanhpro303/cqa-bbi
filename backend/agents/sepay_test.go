package agents

import (
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestSePayCapabilityOnlyForStaffAgents(t *testing.T) {
	for _, tc := range []struct {
		name, audience, runtime, kind string
		selected, want                bool
	}{
		{name: "staff native allowed", audience: AudienceStaff, runtime: RuntimeNative, selected: true, want: true},
		{name: "staff native defaults off", audience: AudienceStaff, runtime: RuntimeNative},
		{name: "staff Langflow", audience: AudienceStaff, runtime: RuntimeLangflow, selected: true, want: true},
		{name: "staff Langflow defaults off", audience: AudienceStaff, runtime: RuntimeLangflow},
		{name: "customer Langflow", audience: AudienceCustomer, runtime: RuntimeLangflow, selected: true},
		{name: "customers", audience: AudienceCustomer, runtime: RuntimeNative, selected: true},
		{name: "mixed audience", audience: AudienceAll, runtime: RuntimeNative, selected: true},
		{name: "sales", audience: AudienceStaff, runtime: RuntimeNative, kind: KindSales, selected: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := Agent{Key: "example", Name: "Bot nội bộ", Audience: tc.audience, Runtime: tc.runtime, Kind: tc.kind,
				Provider: "openai", Model: "gpt-5-mini", SystemPrompt: "Trợ lý nội bộ.", Options: Options{SePayLookup: tc.selected, MaxToolCalls: 4}}
			agent, err := Normalize(in)
			if err != nil {
				t.Fatal(err)
			}
			var row models.AIAgent
			agent.ApplyTo(&row)
			restored := FromModel(row)
			if restored.Options.SePayLookup != tc.want || restored.SePayLookupEnabled() != tc.want || restored.Options.MaxToolCalls != 4 {
				t.Fatalf("unexpected options after saving: %+v", restored.Options)
			}
		})
	}
}
