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

	orders, taskOrders := OrderLookupGuide(chat, false), OrderLookupGuide(&task, false)
	if !strings.Contains(orders, orderPrivatePolicy) || strings.Contains(orders, orderTaskPolicy) {
		t.Errorf("order guide of a staff chat = %s", orders)
	}
	if !strings.Contains(taskOrders, orderTaskPolicy) || !strings.Contains(taskOrders, OrderLookupTaskCalls) || strings.Contains(taskOrders, orderPrivatePolicy) {
		t.Errorf("order guide of a task = %s", taskOrders)
	}
	if !strings.Contains(orders, orderFixedPolicy) || strings.Contains(taskOrders, orderChatQuestions) || !strings.Contains(taskOrders, orderFixedLookup+orderFixedResults) {
		t.Errorf("a task's order guide keeps what the ERP asks a chat: %s", taskOrders)
	}
	debt, taskDebt := DebtLookupGuide(chat, false), DebtLookupGuide(&task, false)
	if !strings.Contains(debt, debtFixedPolicy) || !strings.Contains(debt, debtLivePrivatePolicy) || strings.Contains(debt, debtTaskPolicy) {
		t.Errorf("debt guide of a staff chat = %s", debt)
	}
	if !strings.HasSuffix(taskDebt, debtTaskPolicy) || strings.Contains(taskDebt, debtFixedPolicy) {
		t.Errorf("debt guide of a task = %s", taskDebt)
	}
}
