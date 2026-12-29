package handlers

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// serveTenantSectionRules answers the settings query with rules, without a
// database: every other query finds nothing.
func serveTenantSectionRules(t *testing.T, tenantID string, rules map[string]engine.TaskPromptRule) {
	t.Helper()
	database, err := gorm.Open(mysql.New(mysql.Config{DSN: "fixture@tcp(127.0.0.1:3306)/fixture", SkipInitializeWithVersion: true}),
		&gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	var settings []models.AppSetting
	for id, rule := range rules {
		value, err := json.Marshal(rule)
		if err != nil {
			t.Fatal(err)
		}
		settings = append(settings, models.AppSetting{ID: id, TenantID: tenantID, SettingKey: "ai-task-rule:@" + rule.Group + ":" + id, ValuePlain: string(value)})
	}
	if err := database.Callback().Query().After("gorm:query").Register("test:tenant-section-rules", func(tx *gorm.DB) {
		if rows, ok := tx.Statement.Dest.(*[]models.AppSetting); ok && slices.Contains(tx.Statement.Vars, any("ai-task-rule:@%")) {
			*rows = slices.Clone(settings)
		}
	}); err != nil {
		t.Fatal(err)
	}
	savedDB, savedRedis := db.DB, db.RedisClient
	db.DB, db.RedisClient = database, nil
	t.Cleanup(func() {
		db.DB, db.RedisClient = savedDB, savedRedis
		if pool, err := database.DB(); err == nil {
			_ = pool.Close()
		}
	})
}

// An unverified sender on personal Zalo, in a live reply, an Internbot draft
// or a group, reads the prompt a Zalo OA guest reads: the agent's role and
// the team's voice, then the shared rules about the tools the turn was signed
// with, whether the agent reads its guides on demand or inline. What the
// channel adds comes after them.
func TestPersonalZaloUnverifiedTurnsReadTheSharedPrompt(t *testing.T) {
	const (
		persona      = "Xưng em."
		role         = "Trả lời về hàng hoá."
		conversation = "<tin_gan_day>\n10:01 Khách: Chào shop\n</tin_gan_day>"
	)
	rules := map[string]engine.TaskPromptRule{
		"everyone":  {Group: "chatbot", Title: "Xưng hô", Value: "Gọi khách là anh/chị."},
		"mapped":    {Group: "chatbot", Title: "Hỏi kỳ", Value: "Hỏi rõ thời gian.", AITools: []string{"lookup_debt"}},
		"docs":      {Group: "chatbot", Title: "Tra tài liệu", Value: "Nêu tên tài liệu đã dùng.", Tools: []string{"search_knowledge"}},
		"debt":      {Group: "chatbot", Title: "Tra công nợ", Value: "Nêu kỳ công nợ.", Tools: []string{"lookup_debt"}},
		"complaint": {Group: "complaints", Title: "Khiếu nại", Value: "Xin ảnh lỗi trước.", Tools: []string{agents.ToolComplaintRecord}},
		"personal":  {Group: agents.SectionPersonalZalo, Title: "Zalo cá nhân", Value: "Ký tên cuối tin."},
	}
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	serveTenantSectionRules(t, "tenant", rules)
	model := &answerModel{}
	installNativeRuntime(t, model)
	text := func(key string) string { return strings.TrimSpace(engine.TaskPromptText("tenant", key)) }
	lead := text(engine.PromptPZGuestChannelLead)

	for _, tc := range []struct {
		name    string
		options personalZaloAIOptions
		group   bool
		// opens and channel are the blocks around the shared part, in order.
		opens, channel []string
		tools          []string
	}{
		{
			name: "live guest", options: personalZaloAIOptions{guest: true, canHandover: true, memory: "Khách từng hỏi mũ."},
			opens:   []string{text(engine.PromptGuestKnowledge), lead, persona, role},
			channel: []string{text(engine.PromptPZHandover), conversation, engine.KnowledgeGrounding("tenant"), "Khách từng hỏi mũ."},
			tools:   []string{"search_knowledge"},
		},
		{
			name: "live guest with complaints", options: personalZaloAIOptions{guest: true, canHandover: true, complaint: true},
			opens:   []string{text(engine.PromptGuestKnowledge), lead, persona, role},
			channel: []string{text(engine.PromptPZHandover), conversation, engine.KnowledgeGrounding("tenant"), text(engine.PromptPZGuestComplaint)},
			tools:   []string{agents.ToolComplaintRecord, "search_knowledge"},
		},
		{
			name: "guest draft", options: personalZaloAIOptions{guest: true, draft: true, memory: "Khách từng hỏi mũ."},
			opens:   []string{text(engine.PromptGuestKnowledge), lead, persona, role},
			channel: []string{text(engine.PromptPZInternbotDraft), conversation, engine.KnowledgeGrounding("tenant"), "Khách từng hỏi mũ."},
			tools:   []string{"search_knowledge"},
		},
		{
			name: "guest draft with complaints", options: personalZaloAIOptions{guest: true, draft: true, complaint: true},
			opens:   []string{text(engine.PromptGuestKnowledge), lead, persona, role},
			channel: []string{text(engine.PromptPZInternbotDraft), conversation, engine.KnowledgeGrounding("tenant"), text(engine.PromptPZGuestComplaint)},
			tools:   []string{agents.ToolComplaintRecord, "search_knowledge"},
		},
		{
			name: "group", group: true, options: personalZaloAIOptions{canHandover: true, memory: "Khách từng hỏi mũ."},
			opens:   []string{persona, role, "Khách từng hỏi mũ.", text(engine.PromptPZHandover)},
			channel: []string{conversation, engine.KnowledgeGrounding("tenant")},
		},
	} {
		for _, inline := range []bool{false, true} {
			name := tc.name + ", guides on demand"
			if inline {
				name = tc.name + ", guides inline"
			}
			t.Run(name, func(t *testing.T) {
				model.requests = nil
				plan := nativePlan("search_knowledge", "search_products", "lookup_debt", agents.ToolComplaintRecord)
				plan.Selection.Agent.ID = "kho-id"
				plan.Selection.Agent.Options.InlineGuides = inline
				plan.Selection.Candidates = []agents.Agent{plan.Selection.Agent}
				options := tc.options
				options.scope, options.plan, options.conversation = "pz-scope", plan, conversation
				req := personalZaloChatbotRequest{
					TenantID: "tenant", ChannelID: "channel", ThreadType: personalZaloThreadUser, ThreadID: "guest-1",
					SenderID: "guest-1", MessageID: "m1", Text: "Bảo hành bao lâu?",
				}
				if inline {
					req.SourceAttachments = []models.WorkAttachmentSource{{MessageID: "m1", Type: "file", URL: "https://file.zdn.vn/x", Name: "don-hang.zip"}}
				}
				ending := engine.PromptZaloClosingEnding
				if tc.group {
					req.ThreadType, req.ThreadID = personalZaloThreadGroup, "group-1"
				}
				if tc.group || options.draft {
					ending = engine.PromptZaloQuietEnding
				}
				channel := models.Channel{ID: "channel", TenantID: "tenant", Metadata: `{"personal_zalo_handover_group_id":"staff-group"}`}
				result, err := newPersonalZaloAI(&config.Config{EncryptionKey: stockFixtureSigningKey}).
					generate(context.Background(), context.Background(), channel, req, map[string]models.AppSetting{}, options)
				if err != nil || result.reply == "" || len(model.requests) != 1 {
					t.Fatalf("result = %+v, %d model calls, %v", result, len(model.requests), err)
				}
				sent := model.requests[0]
				var tools []string
				for _, tool := range sent.Tools {
					tools = append(tools, tool.Name)
				}
				slices.Sort(tools)
				// The tools of a group turn need a live group check, which this
				// fixture has no database for (see TestPersonalZaloNativeAgentAnswersGroup).
				if !tc.group && !slices.Equal(tools, tc.tools) {
					t.Errorf("tools = %v, want %v", tools, tc.tools)
				}
				// The file sent with the message follows the recent chat, on every path.
				if got := strings.Contains(sent.System, conversation) && strings.Contains(sent.System[strings.Index(sent.System, conversation):],
					"<file_da_gui>\n- File \"don-hang.zip\", gửi kèm tin đang trả lời:"); got != inline {
					t.Errorf("told of the file sent = %t, want %t\n%s", got, inline, sent.System)
				}
				blocks := slices.Concat(tc.opens, []string{text(engine.PromptZaloFollowUp), text(ending)}, tc.channel)
				at := 0
				for _, block := range blocks {
					i := strings.Index(sent.System[at:], block)
					if i < 0 {
						t.Fatalf("the prompt lacks this block, or has it out of order: %.80q\n%s", block, sent.System)
					}
					at += i + len(block)
				}
				for name, want := range map[string]bool{
					"everyone": true, "mapped": true, "docs": true, "personal": true,
					"debt": false, "complaint": options.complaint,
				} {
					if got := strings.Contains(sent.System, rules[name].Text()); got != want {
						t.Errorf("section rule %q in the prompt = %t, want %t", name, got, want)
					}
				}
				if want := map[bool]int{true: 1}[options.guest]; strings.Count(sent.System, lead) != want {
					t.Errorf("guest lead appears %d times, want %d", strings.Count(sent.System, lead), want)
				}
				for _, key := range []string{engine.PromptOrderRequest, engine.PromptZaloStockFollowUp} {
					if strings.Contains(sent.System, text(key)) {
						t.Errorf("the prompt has %s, about tools the turn does not have", key)
					}
				}
				if strings.Contains(sent.System, "- tai-lieu:") {
					t.Error("the prompt lists guides the turn cannot read")
				}
			})
		}
	}
}

// The coordinator picks an Internbot draft's agent among all of the team's. A
// guest draft then runs on an agent that can answer a guest: its model, its
// prompt and its tools.
func TestPersonalZaloGuestDraftRunsOnTheAgentThatAnswersGuests(t *testing.T) {
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	savedDB, savedRedis := db.DB, db.RedisClient
	db.DB, db.RedisClient = nil, nil
	t.Cleanup(func() { db.DB, db.RedisClient = savedDB, savedRedis })
	model := &answerModel{}
	installNativeRuntime(t, model)
	plan := nativePlan("lookup_debt")
	debt := plan.Selection.Agent
	docs := debt
	docs.Key, docs.SystemPrompt, docs.Tools = "tu-van", "Tư vấn từ tài liệu.", []string{"search_knowledge"}
	plan.Selection.Candidates = []agents.Agent{debt, docs}
	req := personalZaloChatbotRequest{
		TenantID: "tenant", ChannelID: "channel", ThreadType: personalZaloThreadUser, ThreadID: "guest-1",
		SenderID: "guest-1", MessageID: "m1", Text: "Bảo hành bao lâu?",
	}
	if _, err := newPersonalZaloAI(&config.Config{EncryptionKey: stockFixtureSigningKey}).generate(context.Background(), context.Background(),
		models.Channel{ID: "channel", TenantID: "tenant"}, req, map[string]models.AppSetting{},
		personalZaloAIOptions{scope: "pz-scope", plan: plan, guest: true, draft: true}); err != nil {
		t.Fatal(err)
	}
	if len(model.requests) != 1 {
		t.Fatalf("model calls = %d", len(model.requests))
	}
	sent := model.requests[0]
	if len(sent.Tools) != 1 || sent.Tools[0].Name != "search_knowledge" ||
		!strings.Contains(sent.System, docs.SystemPrompt) || strings.Contains(sent.System, debt.SystemPrompt) {
		t.Fatalf("draft ran with tools %+v and prompt %q", sent.Tools, sent.System)
	}
}

// The grant of an unverified sender: documents only as a dry run, and on a
// turn that takes complaints complaint_record for that turn, simulated for an
// Internbot draft. No other tool of the agent and no guide.
func TestPersonalZaloGuestGrant(t *testing.T) {
	savedDB, savedRedis := db.DB, db.RedisClient
	db.DB, db.RedisClient = nil, nil
	t.Cleanup(func() { db.DB, db.RedisClient = savedDB, savedRedis })
	docs := []string{"search_knowledge"}
	for _, tc := range []struct {
		name              string
		tools             []string
		complaints, draft bool
		group             bool
		want              []string
	}{
		{name: "live", tools: []string{"search_knowledge", "lookup_debt", agents.ToolComplaintRecord}, want: docs},
		{name: "draft", tools: []string{"search_knowledge", "lookup_debt", agents.ToolComplaintRecord}, draft: true, want: docs},
		{name: "draft in a group", tools: []string{"search_knowledge"}, draft: true, group: true, want: docs},
		{name: "live complaint", tools: []string{"search_knowledge", "lookup_debt", agents.ToolComplaintRecord}, complaints: true, want: []string{"search_knowledge", agents.ToolComplaintRecord}},
		{name: "draft complaint", tools: []string{"search_knowledge", agents.ToolComplaintRecord}, complaints: true, draft: true, want: []string{"search_knowledge", agents.ToolComplaintRecord}},
		{name: "complaint-only agent", tools: []string{"lookup_debt", agents.ToolComplaintRecord}, complaints: true, want: []string{agents.ToolComplaintRecord}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := nativePlan(tc.tools...)
			plan.Selection.Agent.ID, plan.Selection.Agent.KnowledgeTags = "kho-id", []string{"bảo hành"}
			req := personalZaloChatbotRequest{TenantID: "tenant", ChannelID: "channel", ThreadType: personalZaloThreadUser,
				ThreadID: "guest-1", SenderID: "guest-1", MessageID: "m1", Text: "Mũ bị nứt"}
			if tc.group {
				req.ThreadType, req.ThreadID = personalZaloThreadGroup, "group-1"
			}
			p := personalZaloGuestGrant(context.Background(), req, plan, tc.complaints, tc.draft)
			if p.TenantID != "tenant" || p.ChannelID != "channel" || p.ZaloUserID != "guest-1" || p.AgentType != agents.TierPublic ||
				!p.PersonalZalo || p.AgentKey != "kho" || p.AgentGuideID != "" || p.CustomerCode != "" || len(p.Groups) != 0 ||
				!slices.Equal(p.KnowledgeTags, []string{"bảo hành"}) || !slices.Equal(p.AgentTools, tc.want) {
				t.Errorf("grant = %+v", p)
			}
			if p.Complaints != tc.complaints || p.DryRun == tc.complaints || p.Simulate != (tc.complaints && tc.draft) ||
				(p.ComplaintTurnID != "") != tc.complaints || p.GroupChat != tc.group || (p.ZaloGroupID != "") != tc.group {
				t.Errorf("complaint and group fields = %+v", p)
			}
		})
	}
}

// A guest complaint turn keeps time after the model to recheck the channel and
// tell staff: what it reads for the prompt runs on the flow's own deadline.
func TestPersonalZaloGuestComplaintReadsOnTheFlowDeadline(t *testing.T) {
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	serveTenantSectionRules(t, "tenant", nil)
	type flowKey struct{}
	reads := 0
	if err := db.DB.Callback().Query().After("gorm:query").Register("test:case-context", func(tx *gorm.DB) {
		if tx.Statement.Table != (models.CustomerCase{}).TableName() {
			return
		}
		reads++
		if tx.Statement.Context.Value(flowKey{}) == nil {
			t.Errorf("read outside the flow's deadline: %s", tx.Statement.SQL.String())
		}
	}); err != nil {
		t.Fatal(err)
	}
	installNativeRuntime(t, &answerModel{})
	plan := nativePlan("search_knowledge", agents.ToolComplaintRecord)
	req := personalZaloChatbotRequest{
		TenantID: "tenant", ChannelID: "channel", ThreadType: personalZaloThreadUser, ThreadID: "guest-1",
		SenderID: "guest-1", MessageID: "m1", Text: "Mũ bị nứt",
	}
	if _, err := newPersonalZaloAI(&config.Config{EncryptionKey: stockFixtureSigningKey}).generate(
		context.Background(), context.WithValue(context.Background(), flowKey{}, true),
		models.Channel{ID: "channel", TenantID: "tenant"}, req, map[string]models.AppSetting{},
		personalZaloAIOptions{scope: "pz-scope", plan: plan, guest: true, complaint: true}); err != nil {
		t.Fatal(err)
	}
	if reads == 0 {
		t.Fatal("the turn read no open complaints")
	}
}

// A live guest turn records its setup: one for every guest an agent answers,
// another for the turns that take complaints, with nothing from the chat. An
// Internbot draft records none.
func TestPersonalZaloGuestRunRecordsItsSetup(t *testing.T) {
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	serveTenantSectionRules(t, "tenant", map[string]engine.TaskPromptRule{
		"docs":      {Group: "chatbot", Title: "Tra tài liệu", Value: "Nêu tên tài liệu đã dùng.", Tools: []string{"search_knowledge"}},
		"debt":      {Group: "chatbot", Title: "Tra công nợ", Value: "Nêu kỳ công nợ.", Tools: []string{"lookup_debt"}},
		"complaint": {Group: "complaints", Title: "Khiếu nại", Value: "Xin ảnh lỗi trước.", Tools: []string{agents.ToolComplaintRecord}},
	})
	installNativeRuntime(t, &answerModel{})
	runtime := &setupRuntime{}
	agents.RegisterRuntime(agents.RuntimeNative, runtime)
	tools := []string{"search_knowledge", "lookup_debt", agents.ToolComplaintRecord}
	run := func(sender, text string, options personalZaloAIOptions) string {
		t.Helper()
		plan := nativePlan(tools...)
		plan.Selection.Agent.ID = "kho-id"
		plan.Selection.Candidates = []agents.Agent{plan.Selection.Agent}
		options.guest, options.scope, options.plan = true, "pz-scope", plan
		options.conversation, options.memory = "10:01 Khách: "+text, "Khách "+sender+" thích mũ."
		runtime.setup = ""
		req := personalZaloChatbotRequest{TenantID: "tenant", ChannelID: "channel", ThreadType: personalZaloThreadUser,
			ThreadID: sender, SenderID: sender, MessageID: "m-" + sender, Text: text}
		if _, err := newPersonalZaloAI(&config.Config{EncryptionKey: stockFixtureSigningKey}).generate(t.Context(), t.Context(),
			models.Channel{ID: "channel", TenantID: "tenant"}, req, nil, options); err != nil {
			t.Fatal(err)
		}
		for _, private := range []string{sender, text, "thích mũ"} {
			if strings.Contains(runtime.setup, private) {
				t.Errorf("the setup holds %q from the chat", private)
			}
		}
		if runtime.setup != "" {
			var setup agents.Setup
			if err := json.Unmarshal([]byte(runtime.setup), &setup); err != nil {
				t.Fatal(err)
			}
			for _, part := range setup.Parts() {
				if !strings.Contains(runtime.prompt, part.Text) {
					t.Errorf("the setup holds %s, which the agent did not read", part.Key)
				}
			}
		}
		return runtime.setup
	}
	asked := run("guest-1", "Bảo hành bao lâu?", personalZaloAIOptions{})
	complained := run("guest-1", "Áo bị rách", personalZaloAIOptions{complaint: true})
	if asked == "" || complained == "" || asked == complained {
		t.Fatalf("setups = %q and %q", asked, complained)
	}
	if other := run("guest-2", "Có giao tỉnh không?", personalZaloAIOptions{}); other != asked {
		t.Error("two guests of one agent have two setups")
	}
	if draft := run("guest-1", "Bảo hành bao lâu?", personalZaloAIOptions{draft: true}); draft != "" {
		t.Error("an Internbot draft recorded a setup")
	}
	for body, tools := range map[string][]string{asked: {"search_knowledge"}, complained: {"search_knowledge", agents.ToolComplaintRecord}} {
		var setup agents.Setup
		if err := json.Unmarshal([]byte(body), &setup); err != nil || !setup.Guest || !setup.PersonalZalo || !slices.Equal(setup.Tools(), tools) {
			t.Errorf("setup = %+v, %v", setup, err)
		}
		if strings.Contains(body, "Nêu kỳ công nợ.") {
			t.Error("the setup has a rule about a tool the guest does not have")
		}
	}
	// Without documents the agent only takes complaints, and is told so.
	tools = []string{agents.ToolComplaintRecord}
	var setup agents.Setup
	if err := json.Unmarshal([]byte(run("guest-1", "Áo bị rách", personalZaloAIOptions{complaint: true})), &setup); err != nil ||
		!strings.HasPrefix(runtime.prompt, engine.GuestComplaintOnlyPrompt("")) || !slices.ContainsFunc(setup.Rules, func(p agents.PromptPart) bool { return p.Text == engine.GuestComplaintOnlyPrompt("") }) {
		t.Errorf("complaints only: setup %+v, %v, prompt %q", setup, err, runtime.prompt)
	}
}
