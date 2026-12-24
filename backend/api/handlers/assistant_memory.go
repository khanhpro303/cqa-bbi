package handlers

import (
	"context"
	"log"

	"github.com/vietbui/chat-quality-agent/agentmemory"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// assistantMemory is what a run of a personal assistant knows besides its
// task, to add to its prompt: the tasks it did before for its owner, and what
// the owner taught the chatbot. A part that cannot be read is left out: the
// task runs without it, as it did before there was any.
func assistantMemory(ctx context.Context, turn agenttask.Turn) string {
	t, store, out := turn.Task, AgentTaskStore(), ""
	past, err := store.PastWorkBlock(ctx, t)
	if err != nil {
		log.Printf("[agent-tasks] task %s past work: %v", t.ID, err)
	} else if past != "" {
		out += "\n\n" + past
	}
	taught, aboutCustomers, err := agentmemory.TaskBlock(ctx, t.TenantID, t.OwnerUserID, turn.Agent.Name, t.Title+"\n"+turn.Input)
	if err == nil && aboutCustomers {
		// Like a read of customers by a tool: recorded before it is used.
		err = store.NoteDataRead(ctx, t.TenantID, t.ID, []string{models.PermCRM})
	}
	if err != nil {
		log.Printf("[agent-tasks] task %s taught memories: %v", t.ID, err)
	} else if taught != "" {
		out += "\n\n" + taught
	}
	return out
}
