package agentmemory

import (
	"context"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// taskHeader opens the block; %s is the assistant's name. A task run has none
// of the memory tools, so it names none.
const taskHeader = `## Điều đã được dạy
Bạn là trợ lý riêng "%s". Dưới đây là điều người giao việc và công ty đã dạy AI của công ty. Làm theo khi hợp với việc này. Ghi nhớ cá nhân mà khác với lời dặn riêng của bạn hoặc mục tiêu của việc thì theo lời dặn và mục tiêu. Đừng chép nguyên văn hay nhắc mã ghi nhớ trong kết quả, vì người khác có thể đọc kết quả.`

// TaskBlock is the memory block of a task run of userID's personal assistant:
// what the person taught the chatbot, and what the company did, within the
// budgets of a chat turn. Memories about customers join only when text (the
// task as the run reads it) names the customer and the person may read every
// customer in the app; about then says the block holds customer data, which
// the caller records before using it. It only reads: a run teaches nothing.
func TaskBlock(ctx context.Context, tenantID, userID, assistant, text string) (block string, aboutCustomers bool, err error) {
	v, err := ViewerForUser(ctx, tenantID, userID)
	if err != nil {
		return "", false, err
	}
	list, err := Visible(ctx, v)
	if err != nil {
		return "", false, err
	}
	// A staff record given to somebody else still has what was taught by the
	// person before them: that is theirs, not userID's.
	list = slices.DeleteFunc(list, func(m models.AgentMemory) bool {
		return m.Scope == models.AgentMemoryPersonal && m.OwnerUserID != "" && m.OwnerUserID != userID
	})
	picked := pickForTask(list, v.Customers.All, text)
	aboutCustomers = slices.ContainsFunc(picked, func(m models.AgentMemory) bool { return len(m.CustomerCodes) > 0 })
	return renderBlock(fmt.Sprintf(taskHeader, engine.UntrustedText(assistant)), "tri_nho", picked, 0, ""), aboutCustomers, nil
}

// pickForTask chooses the memories of a task run, best first: about the
// customers it names, the person's own, the company's, then those about a
// topic. It stops where renderBlock would, so the block never tells of
// memories that were left out.
func pickForTask(list []models.AgentMemory, readsCustomers bool, text string) []models.AgentMemory {
	order := func(m models.AgentMemory) int {
		n := 0
		if m.Scope == models.AgentMemoryCompany {
			n = 1
		}
		if len(m.Topics) > 0 {
			n += 2
		}
		if len(m.CustomerCodes) > 0 {
			n -= 4
		}
		return n
	}
	var picked []models.AgentMemory
	for _, m := range list {
		if len(m.CustomerCodes) > 0 && (!readsCustomers || !slices.ContainsFunc(m.CustomerCodes, func(code string) bool { return mentionsCode(text, code) })) {
			continue
		}
		picked = append(picked, m)
	}
	slices.SortStableFunc(picked, func(a, b models.AgentMemory) int {
		if d := order(a) - order(b); d != 0 {
			return d
		}
		return b.UpdatedAt.Compare(a.UpdatedAt)
	})
	used := 0
	for i, m := range picked {
		used += utf8.RuneCountInString(Line(m))
		if i == promptMaxItems || used > promptMaxRunes {
			return picked[:i]
		}
	}
	return picked
}
