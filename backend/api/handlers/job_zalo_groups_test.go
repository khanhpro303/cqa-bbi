package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/jobevents"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/sepay"
)

func TestJobGroupConfirmation(t *testing.T) {
	ch := models.Channel{Metadata: "{}"}
	meta := map[string]any{"personal_zalo_notification_groups": []string{"123"}, personalzaloalerts.ConfirmedGroupsKey: []string{"123", "456"}}
	if err := normalizePersonalZaloAlertConfirmations(ch, meta, false); !errors.Is(err, errPersonalZaloAlertConfirmationForbidden) {
		t.Fatalf("member added group: %v", err)
	}
	if err := normalizePersonalZaloAlertConfirmations(ch, meta, true); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(meta)
	ch.Metadata = string(raw)
	if strings.Contains(ch.Metadata, "456") {
		t.Fatal("retained unselected confirmation")
	}
	if err := normalizePersonalZaloAlertConfirmations(ch, meta, false); err != nil {
		t.Fatal(err)
	}
	delete(meta, "personal_zalo_notification_groups")
	if err := normalizePersonalZaloAlertConfirmations(ch, meta, true); err != nil || meta[personalzaloalerts.ConfirmedGroupsKey] != nil {
		t.Fatal("confirmation not revoked")
	}
}

func TestSePayPersonalGroupMySQL(t *testing.T) {
	tenant, _, _ := setupSePayMySQL(t)
	ctx := t.Context()
	ch := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, Name: "Staff bot", ChannelType: "personal_zalo_import", ExternalID: "700001", IsActive: true, CredentialsEncrypted: []byte("fixture"), Metadata: `{"personal_zalo_alert_confirmed_groups":["700101"],"personal_zalo_notification_groups":["700101"]}`}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.DB.Create(&ch).Error)
	t.Cleanup(func() {
		db.DB.Where("channel_id = ?", ch.ID).Delete(&models.PersonalZaloThreadApproval{})
		db.DB.Delete(&ch)
	})
	bot := models.Channel{
		ID: pkg.NewUUID(), TenantID: tenant, Name: "Paused Internbot", ChannelType: "personal_zalo_import",
		ExternalID: "700002", IsActive: true, CredentialsEncrypted: []byte("fixture"),
		Metadata: `{"chatbot_mode":"internbot","internbot_enabled":false}`,
	}
	must(db.DB.Create(&bot).Error)
	t.Cleanup(func() { db.DB.Delete(&bot) })
	approval := models.PersonalZaloThreadApproval{ChannelID: ch.ID, AccountExternalID: ch.ExternalID, ThreadType: "group", ThreadID: "700101", DisplayName: "Internal", Status: "approved", Present: true, FirstSeenAt: time.Now()}
	must(db.DB.Create(&approval).Error)
	staff := models.User{ID: pkg.NewUUID(), Email: pkg.NewUUID() + "@example.test", Name: "Linked staff", PasswordHash: "fixture"}
	must(db.DB.Create(&staff).Error)
	membership := models.UserTenant{UserID: staff.ID, TenantID: tenant, Role: "member"}
	must(db.DB.Create(&membership).Error)
	entry := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: ch.ID, UserID: staff.ID, ZaloUserID: "700201", Status: "active"}
	must(db.DB.Create(&entry).Error)
	t.Cleanup(func() {
		db.DB.Delete(&entry)
		db.DB.Delete(&membership)
		db.DB.Delete(&staff)
	})
	type notice struct {
		GroupID        string   `json:"groupId"`
		ChannelID      string   `json:"channelId"`
		DeliveryID     string   `json:"deliveryId"`
		Text           string   `json:"text"`
		StaffMemberIDs []string `json:"staffMemberIds"`

		BotChannels map[string]string `json:"botChannels"`
	}
	posts := make(chan notice, 4)
	var refusal string // a 409 body, for a group the gateway cannot verify
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/accounts":
			fmt.Fprintf(w, `{"accounts":[{"id":"bound","tenantId":"%s","channelId":"%s","accountExternalId":"700001","zaloUid":"700001","status":"connected"}]}`, tenant, ch.ID)
		case "POST /api/v1/accounts/bound/staff/notice":
			var body notice
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			posts <- body
			if refusal != "" {
				w.WriteHeader(http.StatusConflict)
				fmt.Fprint(w, refusal)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer gateway.Close()
	for _, key := range []string{"JWT_SECRET", "ENCRYPTION_KEY", "PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", "DB_PASSWORD"} {
		t.Setenv(key, strings.Repeat("x", 32))
	}
	t.Setenv("PERSONAL_ZALO_GATEWAY_BASE_URL", gateway.URL)
	job := createSePayJob(t, tenant, "incoming", sepay.DefaultConfig())
	out := notifications.OutputConfig{Type: "zalo", ChannelID: ch.ID, GroupID: approval.ThreadID}
	raw, _ := json.Marshal([]notifications.OutputConfig{out})
	must(notifications.ValidateZaloOutputs(ctx, tenant, string(raw)))
	if notifications.ValidateZaloOutputs(ctx, pkg.NewUUID(), string(raw)) == nil {
		t.Fatal("foreign tenant accepted")
	}
	// The company sends no notices from a staff member's own Zalo.
	must(db.DB.Model(&models.Channel{}).Where("id = ?", ch.ID).Update("metadata", strings.Replace(ch.Metadata, "{", `{"staff_account":true,`, 1)).Error)
	if notifications.ValidateZaloOutputs(ctx, tenant, string(raw)) == nil {
		t.Fatal("a staff member's own Zalo accepted")
	}
	must(db.DB.Model(&models.Channel{}).Where("id = ?", ch.ID).Update("metadata", ch.Metadata).Error)
	must(db.DB.Model(&job).Update("outputs", string(raw)).Error)
	d := jobevents.NewDispatcher(db.DB)
	d.Send = jobevents.DefaultSender
	tx := models.SePayTransaction{ID: pkg.NewUUID(), TenantID: tenant, SePayID: 900001, TransactionDate: time.Now(), TransferAmount: 200000, TransferType: sepay.DirectionOut}
	fire := func() { t.Helper(); _, err := d.Fire(ctx, sepay.Event(tx)); must(err) }
	fire()
	if len(posts) != 0 {
		t.Fatal("outgoing transfer sent")
	}
	tx.SePayID++
	tx.TransferType = sepay.DirectionIn
	fire()
	fire()
	if len(posts) != 1 {
		var row models.JobEventDelivery
		db.DB.Where("job_id = ?", job.ID).Last(&row)
		t.Fatalf("expected a single notice, got %d, %+v", len(posts), row)
	}
	post := <-posts
	if len(post.BotChannels) != 1 || post.BotChannels[bot.ID] != bot.ExternalID {
		t.Fatalf("missing paused Internbot binding: %+v", post.BotChannels)
	}
	if post.GroupID != approval.ThreadID || post.ChannelID != ch.ID || len(post.DeliveryID) != 64 || post.Text == "" ||
		len(post.StaffMemberIDs) != 1 || post.StaffMemberIDs[0] != entry.ZaloUserID {
		t.Fatalf("bad payload %+v", post)
	}
	dest, err := notifications.ResolveDestination(ctx, tenant, out)
	must(err)
	if result := d.SendTest(ctx, job, sepay.Event(tx)); result.Sent != 1 {
		t.Fatalf("SePay test failed: %+v", result)
	}
	if test := <-posts; test.BotChannels[bot.ID] != bot.ExternalID {
		t.Fatal("test send omitted the paused Internbot")
	}

	// Staff recorded on an OA and linked to this account are staff here too,
	// with or without a CQA login.
	oa := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, Name: "OA", ChannelType: "zalo_oa", ExternalID: "800001", IsActive: true, CredentialsEncrypted: []byte("fixture"), Metadata: "{}"}
	must(db.DB.Create(&oa).Error)
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.PersonalZaloIdentityLink{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.ZaloWhitelist{})
		db.DB.Delete(&oa)
	})
	verified := time.Now()
	link := func(peer, user, status, account string, verifiedAt *time.Time) {
		t.Helper()
		record := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oa.ID, UserID: user, ZaloUserID: "8" + peer, Name: peer, Status: status}
		must(db.DB.Create(&record).Error)
		must(db.DB.Create(&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: ch.ID, AccountExternalID: account,
			Kind: "staff", TargetID: record.ID, SenderID: &peer, VerifiedAt: verifiedAt, ExpiresAt: time.Now().Add(time.Hour)}).Error)
	}
	link("700301", staff.ID, "active", ch.ExternalID, &verified)
	link("700302", "", "active", ch.ExternalID, &verified)
	link("700303", staff.ID, "active", ch.ExternalID, nil)            // invited, not verified
	link("700304", staff.ID, "active", "700009", &verified)           // seen by another account
	link("700305", pkg.NewUUID(), "active", ch.ExternalID, &verified) // left the workspace
	link("700306", staff.ID, "pending", ch.ExternalID, &verified)     // revoked on the OA
	checkStaff := func(want ...string) {
		t.Helper()
		must(dest.SendTest(ctx))
		if got := (<-posts).StaffMemberIDs; !slices.Equal(got, want) {
			t.Fatalf("staff = %v, want %v", got, want)
		}
	}
	checkStaff("700201", "700301", "700302")
	must(db.DB.Model(&entry).Update("status", "pending").Error)
	checkStaff("700301", "700302")
	must(db.DB.Model(&entry).Update("status", "active").Error)

	// Account owners are read as they are at each send, not from the channel
	// the destination was resolved with.
	withOwner := strings.Replace(ch.Metadata, "{", `{"account_owners":[{"account_external_id":"700501","user_id":"`+staff.ID+`"}],`, 1)
	must(db.DB.Model(&models.Channel{}).Where("id = ?", ch.ID).Update("metadata", withOwner).Error)
	checkStaff("700201", "700301", "700302", "700501")
	must(db.DB.Model(&models.Channel{}).Where("id = ?", ch.ID).Update("metadata", ch.Metadata).Error)
	checkStaff("700201", "700301", "700302")

	// Removing the member from the workspace ends every record they had.
	remove, _ := gin.CreateTestContext(httptest.NewRecorder())
	remove.Request = httptest.NewRequest(http.MethodDelete, "/", nil)
	remove.Params = gin.Params{{Key: "userId", Value: staff.ID}}
	remove.Set("tenant_id", tenant)
	remove.Set("user_id", "owner")
	RemoveUserFromTenant(remove)
	if remove.Writer.Status() != http.StatusOK {
		t.Fatalf("remove member: %d", remove.Writer.Status())
	}
	checkStaff("700302")
	must(db.DB.Create(&membership).Error)
	must(db.DB.Model(&entry).Updates(map[string]any{"user_id": staff.ID, "status": "active"}).Error)

	refusal = `{"error":"group_members_unverified","total":3,"members":[{"id":"700401","name":"Anh Tư"},{"id":"700402","name":""}]}`
	err = dest.SendTest(ctx)
	<-posts
	var unverified *personalzaloalerts.UnverifiedMembersError
	if !errors.As(err, &unverified) || unverified.Total != 3 || errors.Is(err, personalzaloalerts.ErrUnconfirmed) {
		t.Fatalf("unverified members: %v", err)
	}
	for _, part := range []string{ch.Name, "Anh Tư", "ID 700402", "1 tài khoản khác"} {
		if !strings.Contains(err.Error(), part) {
			t.Fatalf("%q does not name %q", err, part)
		}
	}
	refusal = ""
	must(db.DB.Where("tenant_id = ?", tenant).Delete(&models.PersonalZaloIdentityLink{}).Error)

	must(db.DB.Model(&bot).Update("is_active", false).Error)
	must(dest.SendTest(ctx))
	if test := <-posts; len(test.BotChannels) != 0 {
		t.Fatalf("inactive channel trusted: %+v", test.BotChannels)
	}

	// An import-only account and a paused legacy Chatbot have the same settings.
	legacy := models.Channel{
		ID: pkg.NewUUID(), TenantID: tenant, Name: "Personal Zalo", ChannelType: ch.ChannelType,
		ExternalID: "700003", IsActive: true, CredentialsEncrypted: []byte("fixture"), Metadata: "{}",
	}
	must(db.DB.Create(&legacy).Error)
	t.Cleanup(func() { db.DB.Delete(&legacy) })
	conv := models.Conversation{
		ID: pkg.NewUUID(), TenantID: tenant, ChannelID: legacy.ID, ExternalConversationID: "user:700201",
		Metadata: `{"account_external_id":"700003","thread_type":"user"}`,
	}
	must(db.DB.Create(&conv).Error)
	t.Cleanup(func() { db.DB.Delete(&conv) })
	checkLegacy := func(reason string, want string) {
		t.Helper()
		must(dest.SendTest(ctx))
		if got := (<-posts).BotChannels[legacy.ID]; got != want {
			t.Fatalf("%s: legacy bot UID = %q, want %q", reason, got, want)
		}
	}
	checkLegacy("imported conversation alone", "")
	session := models.ChatSession{
		ID: "pz:" + pkg.NewUUID(), TenantID: tenant, ChannelID: legacy.ID, ConversationID: conv.ID,
		SubjectType: "user", SubjectID: "700201", Source: models.ChatSessionSourceInternbot,
		StartedAt: time.Now(), LastActivityAt: time.Now(), Intents: "[]", Products: "[]", Issues: "[]",
	}
	must(db.DB.Create(&session).Error)
	t.Cleanup(func() { db.DB.Delete(&session) })
	checkLegacy("unrelated session source", "")
	must(db.DB.Model(&session).Update("source", models.ChatSessionSourcePersonalZalo).Error)
	checkLegacy("personal Chatbot session on the same account", legacy.ExternalID)
	must(db.DB.Model(&session).Update("tenant_id", pkg.NewUUID()).Error)
	checkLegacy("session from another tenant", "")
	must(db.DB.Model(&session).Updates(map[string]any{"tenant_id": tenant, "channel_id": ch.ID}).Error)
	checkLegacy("session from another channel", "")
	must(db.DB.Model(&session).Update("channel_id", legacy.ID).Error)
	must(db.DB.Model(&conv).Update("metadata", `{"account_external_id":"700004"}`).Error)
	checkLegacy("different Zalo account", "")

	must(db.DB.Model(&bot).Update("is_active", true).Error)
	must(db.DB.Delete(&membership).Error)
	if err := dest.Notifier.Send(ctx, "", "staff removed"); !errors.Is(err, personalzaloalerts.ErrNoLinkedStaff) || len(posts) != 0 {
		t.Fatalf("unlinked staff still usable: %v", err)
	}
	must(db.DB.Create(&membership).Error)
	must(db.DB.Model(&approval).Update("present", false).Error)
	if dest.Notifier.Send(ctx, "", "revoked") == nil || notifications.ValidateZaloOutputs(ctx, tenant, string(raw)) == nil || len(posts) != 0 {
		t.Fatal("revoked approval still usable")
	}
}

// One employee has a different Zalo ID on the OA and on the personal account.
// A job that notifies a group on each must keep the two paths apart: the OA
// sends through the OA API to its CRM group, the personal account through the
// gateway with the IDs that account knows, and one failing leaves the other alone.
func TestSePayNoticeKeepsOAAndPersonalZaloApartMySQL(t *testing.T) {
	tenant, _, _ := setupSePayMySQL(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	key := strings.Repeat("x", 32)
	for _, name := range []string{"JWT_SECRET", "ENCRYPTION_KEY", "PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", "DB_PASSWORD"} {
		t.Setenv(name, key)
	}
	t.Setenv("PERSONAL_ZALO_GATEWAY_BASE_URL", "http://zalo-gateway.test")

	secret, err := pkg.Encrypt([]byte(`{"app_id":"app","access_token":"oa-token","refresh_token":"oa-refresh","oa_id":"810001"}`), key)
	must(err)
	oa := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, Name: "OA", ChannelType: "zalo_oa", ExternalID: "810001", IsActive: true, CredentialsEncrypted: secret, Metadata: "{}"}
	personal := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, Name: "Cá nhân", ChannelType: "personal_zalo_import", ExternalID: "710001", IsActive: true,
		CredentialsEncrypted: []byte("fixture"), Metadata: `{"personal_zalo_alert_confirmed_groups":["710101"]}`}
	must(db.DB.Create(&oa).Error)
	must(db.DB.Create(&personal).Error)
	oaGroup := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oa.ID, Name: "Nhóm OA", ZaloGroupID: "810101"}
	must(db.DB.Create(&oaGroup).Error)
	must(db.DB.Create(&models.PersonalZaloThreadApproval{ChannelID: personal.ID, AccountExternalID: personal.ExternalID, ThreadType: "group", ThreadID: "710101",
		DisplayName: "Nhóm cá nhân", Status: "approved", Present: true, FirstSeenAt: time.Now()}).Error)
	employee := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oa.ID, ZaloUserID: "810201", Name: "Nhân viên", Status: "active"}
	must(db.DB.Create(&employee).Error)
	peer, verified := "710201", time.Now()
	must(db.DB.Create(&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: personal.ID, AccountExternalID: personal.ExternalID,
		Kind: "staff", TargetID: employee.ID, SenderID: &peer, VerifiedAt: &verified, ExpiresAt: time.Now().Add(time.Hour)}).Error)
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.PersonalZaloIdentityLink{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.ZaloWhitelist{})
		db.DB.Where("channel_id = ?", personal.ID).Delete(&models.PersonalZaloThreadApproval{})
		db.DB.Unscoped().Where("tenant_id = ?", tenant).Delete(&models.CRMGroup{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.Channel{})
	})

	var viaOA, viaGateway []string
	oaReply, gatewayStatus, gatewayReply := `{"error":0,"data":{"message_id":"m1","group_id":"810101"}}`, http.StatusNoContent, ""
	previous := http.DefaultTransport
	http.DefaultTransport = warehouseFixtureTransport(func(req *http.Request) (*http.Response, error) {
		var body string
		if req.Body != nil {
			raw, _ := io.ReadAll(req.Body)
			body = string(raw)
		}
		status, reply := http.StatusOK, ""
		switch {
		case req.URL.Host == "openapi.zalo.me":
			if token := req.Header["access_token"]; !slices.Equal(token, []string{"oa-token"}) {
				t.Errorf("OA request without the OA token: %s", req.URL)
			}
			viaOA = append(viaOA, req.URL.Path+" "+body)
			reply = oaReply
		case req.URL.Host == "zalo-gateway.test" && req.Method == http.MethodGet:
			reply = fmt.Sprintf(`{"accounts":[{"id":"bound","tenantId":"%s","channelId":"%s","accountExternalId":"710001","zaloUid":"710001","status":"connected"}]}`, tenant, personal.ID)
		case req.URL.Host == "zalo-gateway.test":
			viaGateway = append(viaGateway, req.URL.Path+" "+body)
			status, reply = gatewayStatus, gatewayReply
		default:
			t.Errorf("unexpected request %s", req.URL)
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}, "X-Zalo-Message-Id": {"900100"}}, Body: io.NopCloser(strings.NewReader(reply)), Request: req}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = previous })

	toOA := notifications.OutputConfig{Type: "zalo", ChannelID: oa.ID, GroupID: oaGroup.ID}
	toPersonal := notifications.OutputConfig{Type: "zalo", ChannelID: personal.ID, GroupID: "710101"}
	job := createSePayJob(t, tenant, "both", sepay.DefaultConfig())
	outputs, _ := json.Marshal([]notifications.OutputConfig{toOA, toPersonal})
	must(notifications.ValidateZaloOutputs(ctx, tenant, string(outputs)))
	job.Outputs = string(outputs)
	must(db.DB.Model(&job).Update("outputs", job.Outputs).Error)
	d := jobevents.NewDispatcher(db.DB)
	d.Send = jobevents.DefaultSender
	event := sepay.Event(models.SePayTransaction{ID: pkg.NewUUID(), TenantID: tenant, SePayID: 910001, TransactionDate: time.Now(), TransferAmount: 200000, TransferType: sepay.DirectionIn})
	send := func(wantSent int) jobevents.Outcome {
		t.Helper()
		viaOA, viaGateway = nil, nil
		result := d.SendTest(ctx, job, event)
		if result.Sent != wantSent || len(viaOA) != 1 || len(viaGateway) != 1 {
			t.Fatalf("outcome %+v, OA %q, gateway %q", result, viaOA, viaGateway)
		}
		return result
	}

	send(2)
	if !strings.Contains(viaOA[0], `"group_id":"810101"`) || strings.Contains(viaOA[0], "710101") || strings.Contains(viaOA[0], "710201") {
		t.Fatalf("OA request = %s", viaOA[0])
	}
	if !strings.HasPrefix(viaGateway[0], "/api/v1/accounts/bound/staff/notice ") || !strings.Contains(viaGateway[0], `"groupId":"710101"`) ||
		!strings.Contains(viaGateway[0], `"staffMemberIds":["710201"]`) {
		t.Fatalf("gateway request = %s", viaGateway[0])
	}
	// A real notice is remembered by its Zalo message on both channels, a test is not.
	if _, err := d.Fire(ctx, event); err != nil {
		t.Fatal(err)
	}
	var tracked []models.SePayNoticeMessage
	must(db.DB.Where("tenant_id = ?", tenant).Find(&tracked).Error)
	messages := map[string]string{}
	for _, row := range tracked {
		if row.MessageID != nil {
			messages[row.ChannelID+" "+row.ThreadID+" "+row.OutputGroupID] = *row.MessageID
		}
	}
	if len(tracked) != 2 || messages[personal.ID+" 710101 710101"] != "900100" || messages[oa.ID+" 810101 "+oaGroup.ID] == "" {
		t.Fatalf("tracked notices: %v", messages)
	}

	gatewayStatus, gatewayReply = http.StatusServiceUnavailable, `{"error":"group_roster_unavailable","reason":"hidden"}`
	if result := send(1); len(result.Errors) != 1 || !strings.Contains(result.Errors[0], personal.Name) {
		t.Fatalf("personal account failure: %+v", result)
	}
	gatewayStatus, gatewayReply = http.StatusNoContent, ""
	oaReply = `{"error":-230,"message":"fixture"}`
	if result := send(1); len(result.Errors) != 1 || strings.Contains(result.Errors[0], personal.Name) {
		t.Fatalf("OA failure: %+v", result)
	}

	// Neither account accepts the other's group.
	for _, crossed := range []notifications.OutputConfig{
		{Type: "zalo", ChannelID: oa.ID, GroupID: "710101"},
		{Type: "zalo", ChannelID: personal.ID, GroupID: oaGroup.ID},
		{Type: "zalo", ChannelID: personal.ID, GroupID: oaGroup.ZaloGroupID},
	} {
		if _, err := notifications.ResolveDestination(ctx, tenant, crossed); err == nil {
			t.Fatalf("accepted a group of the other account: %+v", crossed)
		}
	}
}
