package agents

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
)

type recordingRuntime struct {
	inputs []RunInput
	reply  string
}

func (r *recordingRuntime) Run(_ context.Context, in RunInput) (RunResult, error) {
	r.inputs = append(r.inputs, in)
	return RunResult{Text: r.reply, Usage: Usage{Provider: "openai", Model: "gpt-5-mini", InputTokens: 10, OutputTokens: 3, HasUsage: true}}, nil
}

// A native turn takes the caller's prompt and tokens as a Langflow run
// would, ignores the Langflow address and flow, and needs no flow.
func TestNativeTurnRunsLikeAFlow(t *testing.T) {
	saved := db.RedisClient
	db.RedisClient = nil
	t.Cleanup(func() { db.RedisClient = saved })
	rt := &recordingRuntime{reply: "Dạ còn ạ."}
	turn := NativeTurn{Runtime: rt, Agent: Agent{TenantID: "t", Key: "kho"}, Tier: TierPublic}
	if !engine.RunsWithoutLangflow(turn) {
		t.Fatal("a native turn must run without Langflow")
	}
	res, err := turn.RunFlowWithCustomerUsage(context.Background(), "session", "zalo-1", "còn hàng không?",
		"https://langflow", "key", "flow", "KH01", "permission", "agent-token", "Prompt.")
	if err != nil || res.Text != "Dạ còn ạ." || res.Provider != "openai" || !res.HasUsage {
		t.Fatalf("result = %+v %v", res, err)
	}
	in := rt.inputs[0]
	if in.Input != "còn hàng không?" || in.SystemPrompt != "Prompt." || in.PermissionToken != "permission" ||
		in.AgentToken != "agent-token" || in.CustomerCode != "KH01" || in.SenderID != "zalo-1" || in.Tier != TierPublic || in.Agent.Key != "kho" {
		t.Fatalf("run input = %+v", in)
	}
	var flow *engine.LangflowClient
	if engine.RunsWithoutLangflow(flow) {
		t.Fatal("the Langflow client needs its flow")
	}
}

// Without Langflow's memory, the native turn keeps the session's exchanges:
// the next turn reads them, a retried message replaces its own exchange,
// an Internbot draft is not kept, and caller history wins.
func TestNativeTurnTranscriptRedis(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { _ = client.Close() })
	saved := db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = saved })
	ctx := context.Background()
	session := "personal-zalo-test-" + time.Now().Format("150405.000000000")
	t.Cleanup(func() { client.Del(ctx, transcriptKey("t", session)) })

	rt := &recordingRuntime{}
	run := func(msgID, text, reply string, forget bool, history []chatmemory.RecentTurn) RunInput {
		t.Helper()
		rt.reply = reply
		turn := NativeTurn{Runtime: rt, Agent: Agent{TenantID: "t", Key: "kho"}, UserText: text, MessageID: msgID, Forget: forget, History: history}
		if _, err := turn.RunFlowWithCustomerUsage(ctx, session, "u", text+"\n\n(guide)", "", "", "", "", "", "", "P"); err != nil {
			t.Fatal(err)
		}
		return rt.inputs[len(rt.inputs)-1]
	}
	if in := run("m1", "Mũ DOGO còn không?", "Dạ còn 3 chiếc ạ.", false, nil); len(in.History) != 0 {
		t.Fatalf("first turn history = %+v", in.History)
	}
	in := run("m2", "Giá bao nhiêu?", "Dạ 450k ạ.", false, nil)
	if len(in.History) != 2 || in.History[0] != (chatmemory.RecentTurn{Speaker: "Khách", Text: "Mũ DOGO còn không?"}) ||
		in.History[1] != (chatmemory.RecentTurn{Speaker: "Bot", Text: "Dạ còn 3 chiếc ạ."}) {
		t.Fatalf("second turn history = %+v", in.History)
	}
	// The gateway sends m2 again: it does not see itself, and it is kept once.
	if in := run("m2", "Giá bao nhiêu?", "Dạ 450 nghìn ạ.", false, nil); len(in.History) != 2 {
		t.Fatalf("retried turn history = %+v", in.History)
	}
	if n := client.LLen(ctx, transcriptKey("t", session)).Val(); n != 2 {
		t.Fatalf("transcript entries = %d, want 2", n)
	}
	run("m3", "Soạn giúp", "Bản nháp cho giám sát", true, nil)
	if in := run("m4", "Ok", "Dạ.", false, nil); len(in.History) != 4 || in.History[3].Text != "Dạ 450 nghìn ạ." {
		t.Fatalf("draft must not be kept: %+v", in.History)
	}
	given := []chatmemory.RecentTurn{{Speaker: "Khách", Text: "từ chat memory"}}
	if in := run("m5", "x", "y", false, given); len(in.History) != 1 || in.History[0].Text != "từ chat memory" {
		t.Fatalf("caller history = %+v", in.History)
	}
	// The transcript goes on meanwhile: a turn without a history of its own
	// does not find a gap.
	if in := run("m6", "x", "y", true, nil); len(in.History) != 8 || in.History[7].Text != "y" {
		t.Fatalf("history after the caller's = %+v", in.History)
	}
}
