package handlers

import (
	"regexp"
	"testing"

	"github.com/vietbui/chat-quality-agent/engine"
)

// Every task the app can bill has a name and a place, taken from the lists
// the app keeps. The keys go into SQL as they are.
func TestAICostPurposes(t *testing.T) {
	plain := regexp.MustCompile(`^[a-z0-9_]+$`)
	for key, p := range aiCostPurposes() {
		if !plain.MatchString(key) || p.Key != key {
			t.Errorf("purpose %q has key %q", key, p.Key)
		}
		if p.Label == "" || p.Label == key || aiCostAreas[p.Area] == "" {
			t.Errorf("purpose %+v has no name or no area", p)
		}
		if p.Area == aiCostAreaOther && key != aiCostUntagged {
			t.Errorf("%s belongs nowhere: give the group of its list an area in aiCostPurposes", key)
		}
	}
	for _, option := range engine.AITaskModelOptions() {
		if p := aiCostPurposeOf(option.Key); p.Label != option.Label {
			t.Errorf("%s = %q, the Model tác vụ tab says %q", option.Key, p.Label, option.Label)
		}
	}
	for key, area := range map[string]string{
		engine.PromptIntentClassifier: "conversation", engine.PromptComplaintMatch: "complaint", engine.PromptInternalWork: "conversation",
		engine.PromptInternalWorkStream: "internal_work", engine.AITaskQC: "analysis", engine.PromptComplaintTitle: "complaint",
		engine.PromptSalesMissionOpening: "sales", agentTaskCostTask: "assistant", engine.AITaskAppChat: "assistant",
		"order_cart_checkout_intent": "erp", salesAssignmentAITask: "sales", "la-hoac": aiCostAreaOther,
	} {
		if got := aiCostPurposeOf(key).Area; got != area {
			t.Errorf("%s is in %q, want %q", key, got, area)
		}
	}
	for _, row := range []struct{ source, agentType, task, want string }{
		{"chatbot", "public", "", aiCostBotReply}, {"chatbot", "", "", aiCostBotReply}, {"chatbot", "private", "", aiCostBotReplyStaff},
		{"job", "", "", aiCostUntagged}, {"", "", "", aiCostUntagged}, {"chatbot", "private", "x", "x"},
	} {
		if got := aiCostPurposeKey(row.source, row.agentType, row.task); got != row.want {
			t.Errorf("%+v = %s", row, got)
		}
	}
}
