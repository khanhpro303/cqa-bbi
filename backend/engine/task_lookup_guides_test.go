package engine

import (
	"strings"
	"testing"
)

// The lookup guides of a task run say what works with no chat: nothing is
// asked back, "tất cả" is a choice the agent makes, and lookup_debt is not
// among its tools. A chat's guides stay as they are.
func TestLookupGuidesOfATaskRun(t *testing.T) {
	chat := &GroupPermissionContext{AgentType: "private"}
	task := *chat
	task.AgentTaskID = "task"

	text := func(key string) string { return DefaultToolText(key, nil) }
	orders, taskOrders := OrderLookupGuide(chat, false), OrderLookupGuide(&task, false)
	if !strings.Contains(orders, text(PromptToolOrderStaffRules)) || strings.Contains(orders, text(PromptToolOrderTaskRules)) {
		t.Errorf("order guide of a staff chat = %s", orders)
	}
	if !strings.Contains(taskOrders, text(PromptToolOrderTaskRules)) || !strings.Contains(taskOrders, OrderLookupTaskCalls) || strings.Contains(taskOrders, text(PromptToolOrderStaffRules)) {
		t.Errorf("order guide of a task = %s", taskOrders)
	}
	if !strings.Contains(orders, text(PromptToolOrderRules)+"\n"+orderChatQuestions+"\n"+text(PromptToolOrderResultRules)) || strings.Contains(taskOrders, orderChatQuestions) ||
		!strings.Contains(taskOrders, text(PromptToolOrderRules)+"\n"+text(PromptToolOrderResultRules)) {
		t.Errorf("a task's order guide keeps what the ERP asks a chat: %s", taskOrders)
	}
	debt, taskDebt := DebtLookupGuide(chat, false), DebtLookupGuide(&task, false)
	if !strings.Contains(debt, text(PromptToolDebtRules)) || !strings.Contains(debt, debtLivePrivatePolicy) || strings.Contains(debt, text(PromptToolDebtTaskRules)) {
		t.Errorf("debt guide of a staff chat = %s", debt)
	}
	if !strings.HasSuffix(taskDebt, text(PromptToolDebtTaskRules)) || strings.Contains(taskDebt, text(PromptToolDebtRules)) {
		t.Errorf("debt guide of a task = %s", taskDebt)
	}
}
