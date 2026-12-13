package casework_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// A customer who tags staff gives enough evidence for the person in charge:
// the first tag that verifies as staff of the receiving channel wins, an
// unverified tag is skipped, and work assigned earlier keeps its assignee.
func TestTaggedStaffBecomesPersonInChargeMySQL(t *testing.T) {
	connectMySQL(t)
	if err := db.DB.AutoMigrate(&models.Tenant{}, &models.Channel{}, &models.ZaloWhitelist{}, &models.PersonalZaloIdentityLink{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	tenant, channelID := pkg.NewUUID(), pkg.NewUUID()
	cleanup := func() {
		for _, row := range []any{&models.InternalWorkMessageLink{}, &models.CustomerCaseEvent{}, &models.CustomerCase{},
			&models.PersonalZaloIdentityLink{}, &models.ZaloWhitelist{}, &models.Channel{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(row)
		}
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	}
	cleanup()
	t.Cleanup(cleanup)
	for _, row := range []any{
		&models.Tenant{ID: tenant, Name: tenant, Slug: tenant, Settings: "{}"},
		&models.Channel{ID: channelID, TenantID: tenant, Name: "karien", ChannelType: "personal_zalo_import",
			ExternalID: "10003", Metadata: "{}", CredentialsEncrypted: []byte("test")},
		&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channelID, ZaloUserID: "21001", Name: "Mia Huệ", Status: "active"},
		&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channelID, ZaloUserID: "21002", Name: "Hue Vi", Status: "active"},
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2026, 12, 12, 9, 12, 0, 0, time.UTC)
	base := casework.Input{
		TenantID: tenant, ChannelID: channelID, ThreadType: "group", ThreadID: "s062",
		SenderID: "customer", Source: "internbot", Title: "Thanh toán đơn", Detail: "Thanh toán đơn và xác nhận cashback", At: at,
	}

	staffOnly, err := casework.VerifiedMentionStaff(ctx, tenant, channelID, "internbot", []casework.AssigneeCandidate{
		{ZaloID: "21009", Name: "Khách khác"}, {ZaloID: "21002", Name: "Hue Vi"}, {ZaloID: "21001", Name: "Bbi Mia Huệ"}, {ZaloID: "21002", Name: "Hue Vi"},
	})
	if err != nil || len(staffOnly) != 2 || staffOnly[0].ZaloID != "21002" || staffOnly[1].ZaloID != "21001" {
		t.Fatalf("verified staff = %+v, %v", staffOnly, err)
	}

	created := base
	created.TurnID = "two-tags"
	created.AssigneeCandidates = []casework.AssigneeCandidate{{ZaloID: "21009", Name: "Khách khác"}, {ZaloID: "21001", Name: "Bbi Mia Huệ"}, {ZaloID: "21002", Name: "Hue Vi"}}
	work, err := casework.Save(ctx, created)
	if err != nil || work.AssigneeZaloID != "21001" || work.AssigneeName != "Bbi Mia Huệ" || work.AssigneeWhitelistID == "" {
		t.Fatalf("created work = %+v, %v", work, err)
	}

	untagged := base
	untagged.TurnID = "no-tag"
	open, err := casework.Save(ctx, untagged)
	if err != nil || open.AssigneeZaloID != "" {
		t.Fatalf("untagged work = %+v, %v", open, err)
	}
	followup := base
	followup.TurnID, followup.ExistingID, followup.FollowupText = "later-tag", open.ID, "@Hue Vi xử lý giúp chị"
	followup.AssigneeCandidates = []casework.AssigneeCandidate{{ZaloID: "21009"}, {ZaloID: "21002", Name: "Hue Vi"}}
	followup.At = at.Add(time.Hour)
	assigned, err := casework.Save(ctx, followup)
	if err != nil || assigned.ID != open.ID || assigned.AssigneeZaloID != "21002" || assigned.AssigneeName != "Hue Vi" {
		t.Fatalf("follow-up assignment = %+v, %v", assigned, err)
	}
	var assignEvents []models.CustomerCaseEvent
	db.DB.Where("case_id = ? AND kind = ?", open.ID, "assign").Find(&assignEvents)
	if len(assignEvents) != 1 || !strings.Contains(assignEvents[0].Text, "Hue Vi") || assignEvents[0].TurnID != "" {
		t.Fatalf("assign events = %+v", assignEvents)
	}
	if replay, err := casework.SaveOutcome(ctx, followup); err != nil || !replay.Repeated || replay.Event.Kind != "followup" {
		t.Fatalf("replayed follow-up = %+v, %v", replay, err)
	}
	keep := followup
	keep.TurnID, keep.FollowupText = "other-tag", "@Mia Huệ nữa nhé"
	keep.AssigneeCandidates = []casework.AssigneeCandidate{{ZaloID: "21001", Name: "Mia Huệ"}}
	kept, err := casework.Save(ctx, keep)
	if err != nil || kept.AssigneeZaloID != "21002" {
		t.Fatalf("existing assignee changed: %+v, %v", kept, err)
	}

	replyWork := base
	replyWork.TurnID, replyWork.MessageIDs = "reply-original", []string{"reply-original"}
	original, err := casework.Save(ctx, replyWork)
	if err != nil || original.AssigneeZaloID != "" {
		t.Fatalf("reply target = %+v, %v", original, err)
	}
	reply, err := casework.RecordReply(ctx, casework.ReplyInput{
		TenantID: tenant, ChannelID: channelID, ThreadType: "group", ThreadID: "s062",
		SenderID: "customer", TurnID: "reply-with-tag", Source: "internbot", Text: "@Mia Huệ kiểm tra giúp",
		OriginalMessageID: "reply-original", At: at.Add(2 * time.Hour),
		AssigneeCandidates: []casework.AssigneeCandidate{{ZaloID: "21001", Name: "Mia Huệ"}},
	})
	if err != nil || !reply.Updated || reply.Work.ID != original.ID || reply.Work.AssigneeZaloID != "21001" {
		t.Fatalf("reply assignment = %+v, %v", reply, err)
	}

	// A message that only tags staff on verified work names the person in
	// charge once; replaying the turn returns the same event.
	tagOnlyWork := base
	tagOnlyWork.TurnID = "tag-only-target"
	tagOnlyTarget, err := casework.Save(ctx, tagOnlyWork)
	if err != nil || tagOnlyTarget.AssigneeZaloID != "" {
		t.Fatalf("tag-only target = %+v, %v", tagOnlyTarget, err)
	}
	tagOnly := base
	tagOnly.TurnID, tagOnly.ExistingID, tagOnly.At = "tag-only", tagOnlyTarget.ID, at.Add(3*time.Hour)
	tagOnly.AssigneeCandidates = []casework.AssigneeCandidate{{ZaloID: "21009"}, {ZaloID: "21002", Name: "Hue Vi"}}
	tagged, err := casework.AssignFromTurn(ctx, tagOnly)
	if err != nil || tagged.Repeated || tagged.Event.Kind != "assign" || tagged.Event.TurnID == "" ||
		tagged.Work.ID != tagOnlyTarget.ID || tagged.Work.AssigneeZaloID != "21002" {
		t.Fatalf("tag-only assignment = %+v, %v", tagged, err)
	}
	if replay, err := casework.AssignFromTurn(ctx, tagOnly); err != nil || !replay.Repeated || replay.Event.ID != tagged.Event.ID {
		t.Fatalf("replayed tag-only assignment = %+v, %v", replay, err)
	}
	if prior, err := casework.FindTurnOutcome(ctx, tagOnly); err != nil || prior.Event.ID != tagged.Event.ID {
		t.Fatalf("tag-only turn outcome = %+v, %v", prior, err)
	}
	again := tagOnly
	again.TurnID = "tag-only-again"
	again.AssigneeCandidates = []casework.AssigneeCandidate{{ZaloID: "21001", Name: "Mia Huệ"}}
	if kept, err := casework.AssignFromTurn(ctx, again); err != nil || kept.Event.ID != "" {
		t.Fatalf("tag-only replaced the person in charge: %+v, %v", kept, err)
	}

	// Staff verified when the model read the turn can lose the whitelist
	// before the work is saved: the save checks again and assigns nobody.
	revoked := base
	revoked.TurnID = "revoked"
	revoked.AssigneeCandidates = []casework.AssigneeCandidate{{ZaloID: "21003", Name: "Hậu"}}
	revokedRow := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channelID, ZaloUserID: "21003", Name: "Hậu", Status: "active"}
	if err := db.DB.Create(&revokedRow).Error; err != nil {
		t.Fatal(err)
	}
	if staff, err := casework.VerifiedMentionStaff(ctx, tenant, channelID, "internbot", revoked.AssigneeCandidates); err != nil || len(staff) != 1 {
		t.Fatalf("staff before revoke = %+v, %v", staff, err)
	}
	if err := db.DB.Model(&revokedRow).Update("status", "pending").Error; err != nil {
		t.Fatal(err)
	}
	if work, err := casework.Save(ctx, revoked); err != nil || work.ID == "" || work.AssigneeZaloID != "" || work.AssigneeWhitelistID != "" {
		t.Fatalf("revoked staff was assigned: %+v, %v", work, err)
	}

	missing, err := casework.VerifiedMentionStaff(ctx, tenant, pkg.NewUUID(), "internbot", []casework.AssigneeCandidate{{ZaloID: "21001"}})
	if err != nil || len(missing) != 0 {
		t.Fatalf("staff on a missing channel = %+v, %v", missing, err)
	}
}
