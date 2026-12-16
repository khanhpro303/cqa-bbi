package handlers

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/servicequality"
)

// Reuse the isolated MySQL schema in the Messenger CI suite.
func TestBuildPageMySQLFiltersBeforeCapsAndPaginatesExactly(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.Conversation{}, &models.Message{},
		&models.ServiceResolution{}, &models.Job{}, &models.JobRun{}, &models.JobResult{}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, time.October, 15, 5, 0, 0, 0, time.UTC)
	tenantID, otherTenantID := pkg.NewUUID(), pkg.NewUUID()
	createFacebookOAuthTenant(t, database, tenantID)
	createFacebookOAuthTenant(t, database, otherTenantID)
	pageID, pageBID, otherPageID := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	for id, tenant := range map[string]string{pageID: tenantID, pageBID: tenantID, otherPageID: otherTenantID} {
		if err := database.Create(&models.Channel{ID: id, TenantID: tenant, ChannelType: "facebook", Name: id, ExternalID: id, CredentialsEncrypted: []byte("x"), Metadata: "{}"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	policy := servicequality.DefaultPolicy()
	from, to, err := servicequality.DateWindow("", "", now, policy)
	if err != nil {
		t.Fatal(err)
	}
	createdAt := now.Add(-time.Hour)

	seedConversation := func(id, tenant, channel, customer string, sentAt time.Time, senders ...string) []models.Message {
		t.Helper()
		last := sentAt.Add(time.Duration(len(senders)-1) * time.Minute)
		conversation := models.Conversation{
			ID: id, TenantID: tenant, ChannelID: channel, ExternalConversationID: "ext-" + id,
			CustomerName: customer, LastMessageAt: &last, MessageCount: len(senders), Metadata: "{}",
			CreatedAt: createdAt, UpdatedAt: createdAt,
		}
		if err := database.Create(&conversation).Error; err != nil {
			t.Fatalf("seed conversation %s: %v", id, err)
		}
		messages := make([]models.Message, 0, len(senders))
		for i, sender := range senders {
			messages = append(messages, models.Message{
				ID: pkg.NewUUID(), TenantID: tenant, ConversationID: id, ExternalMessageID: fmt.Sprintf("%s-%d", id, i),
				SenderType: sender, Content: sender, ContentType: "text", Attachments: "[]", RawData: "{}",
				SentAt: sentAt.Add(time.Duration(i) * time.Minute), CreatedAt: createdAt,
			})
		}
		if len(messages) > 0 {
			if err := database.Create(&messages).Error; err != nil {
				t.Fatalf("seed messages for %s: %v", id, err)
			}
		}
		return messages
	}

	// This one old, completed conversation alone exceeds the former message cap.
	// A seven-day report must exclude it before fetching history.
	noiseID := pkg.NewUUID()
	seedConversation(noiseID, tenantID, pageID, "old noise", from.AddDate(0, 0, -40), "customer", "agent")
	for offset := 0; offset < 100001; offset += 1000 {
		count := 1000
		if remaining := 100001 - offset; remaining < count {
			count = remaining
		}
		batch := make([]models.Message, count)
		for i := range batch {
			n := offset + i
			batch[i] = models.Message{
				ID: fmt.Sprintf("n%s-%026d", tenantID[:8], n), TenantID: tenantID, ConversationID: noiseID,
				ExternalMessageID: fmt.Sprintf("old-%d", n), SenderType: "system", ContentType: "text",
				Attachments: "[]", RawData: "{}", SentAt: from.AddDate(0, 0, -39).Add(time.Duration(n) * time.Second), CreatedAt: createdAt,
			}
		}
		if err := database.CreateInBatches(&batch, 1000).Error; err != nil {
			t.Fatalf("seed irrelevant historical messages at %d: %v", offset, err)
		}
	}

	// More than 5,000 in-window conversations must be returned over multiple pages.
	relevantConversations := make([]models.Conversation, 5001)
	relevantMessages := make([]models.Message, 5001)
	for i := range relevantConversations {
		conversationID := fmt.Sprintf("r%s-%026d", tenantID[:8], i)
		messageID := fmt.Sprintf("m%s-%026d", tenantID[:8], i)
		at := from.Add(time.Hour + time.Duration(i%60)*time.Minute)
		relevantConversations[i] = models.Conversation{
			ID: conversationID, TenantID: tenantID, ChannelID: pageID, ExternalConversationID: "ext-" + conversationID,
			CustomerName: fmt.Sprintf("Relevant %d", i), LastMessageAt: &at, MessageCount: 1, Metadata: "{}", CreatedAt: createdAt, UpdatedAt: createdAt,
		}
		relevantMessages[i] = models.Message{
			ID: messageID, TenantID: tenantID, ConversationID: conversationID, ExternalMessageID: "ext-" + messageID,
			SenderType: "customer", Content: "need help", ContentType: "text", Attachments: "[]", RawData: "{}", SentAt: at, CreatedAt: createdAt,
		}
	}
	if err := database.CreateInBatches(&relevantConversations, 500).Error; err != nil {
		t.Fatalf("seed relevant conversations: %v", err)
	}
	if err := database.CreateInBatches(&relevantMessages, 500).Error; err != nil {
		t.Fatalf("seed relevant messages: %v", err)
	}

	oldPendingID := pkg.NewUUID()
	seedConversation(oldPendingID, tenantID, pageID, "old pending", from.Add(-24*time.Hour), "customer")
	oldAnsweredID := pkg.NewUUID()
	seedConversation(oldAnsweredID, tenantID, pageID, "old answered", from.Add(-24*time.Hour), "customer", "agent")
	oldResolvedID := pkg.NewUUID()
	resolvedMessages := seedConversation(oldResolvedID, tenantID, pageID, "old resolved", from.Add(-24*time.Hour), "customer")
	if err := database.Create(&models.ServiceResolution{
		ID: pkg.NewUUID(), TenantID: tenantID, ConversationID: oldResolvedID,
		ThroughMessageID: resolvedMessages[0].ID, ThroughAt: resolvedMessages[0].SentAt,
		ResolvedAt: from.Add(-23 * time.Hour), ResolvedBy: pkg.NewUUID(), Note: "done",
	}).Error; err != nil {
		t.Fatalf("seed old resolution: %v", err)
	}

	fromBoundaryID := pkg.NewUUID()
	seedConversation(fromBoundaryID, tenantID, pageID, "from boundary", from, "customer", "agent")
	answeredInPeriodID := pkg.NewUUID()
	seedConversation(answeredInPeriodID, tenantID, pageID, "answered in period", from.Add(24*time.Hour), "customer", "agent")
	toBoundaryID := pkg.NewUUID()
	seedConversation(toBoundaryID, tenantID, pageID, "to boundary", to, "customer", "agent")
	historicalFrom, historicalTo, err := servicequality.DateWindow("2026-09-01", "2026-09-07", now, policy)
	if err != nil {
		t.Fatal(err)
	}
	historicalCrossBoundaryID := pkg.NewUUID()
	seedConversation(historicalCrossBoundaryID, tenantID, pageID, "historical reply after period", historicalTo.Add(-time.Minute), "customer", "agent")

	seedConversation(pkg.NewUUID(), tenantID, pageBID, "other channel", from.Add(time.Hour), "customer")
	seedConversation(pkg.NewUUID(), otherTenantID, otherPageID, "other tenant", from.Add(time.Hour), "customer")

	started := time.Now()
	combinedRows := make([]servicequality.Row, 0, 5004)
	cursor := ""
	pageCount := 0
	answered, onTime, overdue, firstCount := 0, 0, 0, 0
	seenCursors := map[string]bool{}
	for {
		page, err := servicequality.BuildPage(ctx, database, tenantID, pageID, now, from, to, policy, cursor)
		if err != nil {
			t.Fatalf("page %d after %q: %v", pageCount+1, cursor, err)
		}
		pageCount++
		if len(page.AnswerSeconds) != page.Summary.Answered {
			t.Fatal("incomplete page samples")
		}
		answered += page.Summary.Answered
		onTime += page.Summary.OnTime
		overdue += page.Summary.Overdue
		firstCount += len(page.FirstAnswerSeconds)
		for _, row := range page.Rows {
			if len(row.Turns) != 0 || (row.ConversationID == oldPendingID) == row.TurnsDeferred {
				t.Fatalf("bad deferred turns for %s", row.ConversationID)
			}
		}
		combinedRows = append(combinedRows, page.Rows...)
		if page.NextCursor == "" {
			break
		}
		if seenCursors[page.NextCursor] {
			t.Fatalf("pagination cursor repeated: %q", page.NextCursor)
		}
		seenCursors[page.NextCursor] = true
		cursor = page.NextCursor
		if pageCount > 100 {
			t.Fatal("pagination did not terminate within 100 pages")
		}
	}
	t.Logf("seven days, %d pages: %s", pageCount, time.Since(started))
	if pageCount < 2 {
		t.Fatalf("expected multiple report pages, got %d", pageCount)
	}
	combinedIDs := make([]string, 0, len(combinedRows))
	statuses := make(map[string]string, len(combinedRows))
	for _, row := range combinedRows {
		combinedIDs = append(combinedIDs, row.ConversationID)
		statuses[row.ConversationID] = row.Status
	}
	sort.Strings(combinedIDs)
	if got, want := len(combinedIDs), 5004; got != want {
		t.Fatalf("paginated rows = %d, want %d", got, want)
	}
	for _, excluded := range []string{noiseID, oldAnsweredID, oldResolvedID, toBoundaryID} {
		if _, ok := statuses[excluded]; ok {
			t.Errorf("excluded conversation %s was returned", excluded)
		}
	}
	for id, want := range map[string]string{
		oldPendingID: "overdue", fromBoundaryID: "answered", answeredInPeriodID: "answered",
	} {
		if got := statuses[id]; got != want {
			t.Errorf("conversation %s status = %q, want %q", id, got, want)
		}
	}

	complete, err := servicequality.Build(ctx, database, tenantID, pageID, now, from, to, policy)
	if err != nil {
		t.Fatalf("complete report: %v", err)
	}
	if answered != complete.Summary.Answered || onTime != complete.Summary.OnTime || overdue != complete.Summary.Overdue || firstCount != 2 {
		t.Fatalf("compact totals differ from complete report: answered=%d onTime=%d overdue=%d first=%d", answered, onTime, overdue, firstCount)
	}
	visited := 0
	summary, err := servicequality.WalkReport(ctx, database, tenantID, pageID, now, from, to, policy, func(batch *servicequality.Report) error {
		if len(batch.Rows) > 250 {
			t.Fatalf("retained %d rows", len(batch.Rows))
		}
		visited += len(batch.Rows)
		return nil
	})
	if err != nil || visited != len(complete.Rows) || !reflect.DeepEqual(summary, complete.Summary) {
		t.Fatalf("streaming report mismatch: %d rows %+v %v", visited, summary, err)
	}
	allPages, err := servicequality.Build(ctx, database, tenantID, "", now, from, to, policy)
	if err != nil || len(allPages.Rows) != len(complete.Rows)+1 || allPages.Summary.Overdue != complete.Summary.Overdue+1 {
		t.Fatalf("multi-page scope mismatch: %v", err)
	}
	completeIDs := make([]string, 0, len(complete.Rows))
	for _, row := range complete.Rows {
		completeIDs = append(completeIDs, row.ConversationID)
	}
	sort.Strings(completeIDs)
	if fmt.Sprint(completeIDs) != fmt.Sprint(combinedIDs) {
		t.Fatalf("Build rows differ from BuildPage rows: complete=%d paginated=%d", len(completeIDs), len(combinedIDs))
	}
	if complete.Summary.Answered != 2 || complete.Summary.Waiting != 0 || complete.Summary.Overdue != 5002 || complete.Summary.Resolved != 0 {
		t.Fatalf("unexpected complete summary: %+v", complete.Summary)
	}
	// Only the 5,004 visible rows and the manually resolved candidate need a timeline.
	if complete.ConversationsScanned > 5005 {
		t.Fatalf("candidate scan read the tenant's full history: %d", complete.ConversationsScanned)
	}
	if complete.MessagesScanned > 5010 {
		t.Fatalf("weekly report loaded irrelevant messages: %d", complete.MessagesScanned)
	}
	historical, err := servicequality.Build(ctx, database, tenantID, pageID, now, historicalFrom, historicalTo, policy)
	if err != nil {
		t.Fatalf("historical cross-boundary report: %v", err)
	}
	historicalStatus := ""
	for _, row := range historical.Rows {
		if row.ConversationID == historicalCrossBoundaryID {
			historicalStatus = row.Status
			break
		}
	}
	if historicalStatus != "answered" {
		t.Fatalf("reply after historical end did not close the in-window turn: status=%q rows=%d", historicalStatus, len(historical.Rows))
	}

	allFrom, allTo, err := servicequality.DateWindow("all", "", now, policy)
	if err != nil {
		t.Fatalf("all-time date window: %v", err)
	}
	started = time.Now()
	allTime, err := servicequality.Build(ctx, database, tenantID, pageID, now, allFrom, allTo, policy)
	t.Logf("all time: %s", time.Since(started))
	if err != nil {
		t.Fatalf("all-time report over 100,000 messages: %v", err)
	}
	noiseIncluded := false
	for _, row := range allTime.Rows {
		if row.ConversationID == noiseID {
			noiseIncluded = true
			if row.Status != "answered" {
				t.Errorf("all-time historical conversation status = %q, want answered", row.Status)
			}
			break
		}
	}
	if !noiseIncluded || allTime.MessagesScanned <= 100000 {
		t.Fatal("all-time report omitted the conversation containing more than 100,000 historical messages")
	}
}
