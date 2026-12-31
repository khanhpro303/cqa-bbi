package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// Mia writes to the company's bot from her own Zalo, which is a channel of the
// workspace that an admin gave to her. Every check of a 1:1 message takes her for
// staff; a Zalo that is nobody's now gets no answer, not even as a stranger.
func TestStaffOwnZaloWritesToTheBotMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	// On its own: next to a model with a workspace, GORM migrates the plain join
	// table instead, without the member's rights.
	if err := database.AutoMigrate(&models.UserTenant{}); err != nil {
		t.Fatal(err)
	}
	if err := database.AutoMigrate(&models.ZaloWhitelist{}, &models.ZaloCustomer{}, &models.PersonalZaloIdentityLink{}, &models.ActivityLog{},
		&models.Conversation{}, &models.ChatSession{}); err != nil {
		t.Fatal(err)
	}
	const tenant = "own-zalo"
	createFacebookOAuthTenant(t, database, tenant)
	create := func(rows ...any) {
		t.Helper()
		for _, row := range rows {
			if err := database.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	channel := func(id, kind, account, metadata string) models.Channel {
		return models.Channel{ID: id, TenantID: tenant, ChannelType: kind, ExternalID: account, Name: id, IsActive: true,
			CredentialsEncrypted: []byte("fixture"), Metadata: metadata}
	}
	const personal = "personal_zalo_import"
	bot, oa := channel("bot", personal, "101", `{"chatbot_mode":"chatbot"}`), channel("oa", "zalo_oa", "oa", "{}")
	owned := func(account, user string) string {
		return fmt.Sprintf(`{"staff_account":true,"account_owners":[{"account_external_id":%q,"user_id":%q}]}`, account, user)
	}
	mia, spare := channel("mia-zalo", personal, "201", owned("201", "mia")), channel("spare-zalo", personal, "202", owned("202", "gone"))
	create(&bot, &oa, &mia, &spare,
		&models.User{ID: "mia", Name: "Mia", Email: "mia@example.test"}, &models.User{ID: "binh", Name: "Bình", Email: "binh@example.test"},
		&models.UserTenant{TenantID: tenant, UserID: "mia", Role: "member", Permissions: `{"sales_missions":"rw"}`},
		&models.UserTenant{TenantID: tenant, UserID: "binh", Role: "member"},
		&models.ZaloWhitelist{ID: "mia-record", TenantID: tenant, ChannelID: "oa", ZaloUserID: "oa-mia", UserID: "mia", Name: "Mia Sale", Status: "active"})

	stops := func(sender, senderChannel, senderAccount, text string) int {
		t.Helper()
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		req := personalZaloChatbotRequest{TenantID: tenant, ChannelID: bot.ID, AccountExternalID: bot.ExternalID, ThreadType: personalZaloThreadUser,
			ThreadID: sender, SenderID: sender, SenderChannelID: senderChannel, SenderAccountID: senderAccount, Text: text, SentAt: time.Now()}
		if !stopPersonalZaloSibling(c, t.Context(), req) {
			return 0
		}
		return c.Writer.Status()
	}
	identity := func(sender string) personalZaloERPIdentity {
		t.Helper()
		got, err := resolvePersonalZaloERPIdentity(t.Context(), bot, personalZaloChatbotRequest{TenantID: tenant, ChannelID: bot.ID,
			AccountExternalID: bot.ExternalID, ThreadType: personalZaloThreadUser, ThreadID: sender, SenderID: sender})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	users := func(sender string) (work, sales string) {
		t.Helper()
		for _, lock := range []bool{false, true} { // Writes read the same person under a lock.
			if err := database.Transaction(func(tx *gorm.DB) (err error) {
				if work, err = dongNghiepStaffUser(tx, bot, sender, lock); err != nil {
					return err
				}
				sales, err = personalZaloSalesAssignmentUser(tx, bot, sender, lock)
				return err
			}); err != nil {
				t.Fatal(err)
			}
		}
		return work, sales
	}

	// 551 is Mia's own Zalo as the bot sees it, 552 the one nobody owns now.
	if got := stops("551", "mia-zalo", "201", "chào bot"); got != 0 {
		t.Fatalf("Mia is stopped with %d", got)
	}
	if got := identity("551"); got.AgentType != agents.TierPrivate || got.ID != "mia-record" || got.StaffUserID != "mia" {
		t.Errorf("Mia is %+v", got)
	}
	if work, sales := users("551"); work != "mia" || sales != "mia" {
		t.Errorf("internal work of %q, sales missions of %q", work, sales)
	}
	if got := stops("552", "spare-zalo", "202", "còn FF901 không"); got != http.StatusNoContent {
		t.Errorf("a Zalo that nobody owns: %d", got)
	}
	if got := stops("552", "", "", "còn FF901 không"); got != http.StatusNoContent {
		t.Errorf("the same when the gateway could not tell this time: %d", got)
	}
	if got := stops("552", "", "", "verify pzl_code"); got != 0 {
		t.Errorf("linking oneself with a code is stopped: %d", got)
	}
	if got := stops("553", "", "", "còn FF901 không"); got != 0 {
		t.Errorf("a customer is stopped: %d", got)
	}
	if work, sales := users("552"); work != "" || sales != "" {
		t.Errorf("nobody's Zalo works as %q, %q", work, sales)
	}

	members, err := loadPersonalZaloCRMMemberIdentities(database, bot, []string{"551", "552", "553"})
	if err != nil || members["551"].Role != personalZaloStaffIdentity || members["551"].Name != "Mia Sale" || len(members) != 1 {
		t.Errorf("members %+v, error %v", members, err)
	}

	// The screen: Mia needs no link here, Lan of the same list does.
	create(&models.ZaloWhitelist{ID: "lan-record", TenantID: tenant, ChannelID: "oa", ZaloUserID: "oa-lan", UserID: "lan", Name: "Lan", Status: "active"},
		&models.ZaloWhitelist{ID: "local-record", TenantID: tenant, ChannelID: "bot", ZaloUserID: "560", Name: "Tí", Status: "active"})
	screen := gin.New()
	screen.GET("/:channelId", func(c *gin.Context) { c.Set("tenant_id", tenant) }, ListPersonalZaloIdentityOptions)
	shown := httptest.NewRecorder()
	screen.ServeHTTP(shown, httptest.NewRequest(http.MethodGet, "/bot", nil))
	var options struct {
		Staff []struct {
			ID     string `json:"id"`
			UserID string `json:"user_id"`
			Known  bool   `json:"known"`
		} `json:"staff"`
	}
	if err := json.Unmarshal(shown.Body.Bytes(), &options); err != nil || shown.Code != http.StatusOK {
		t.Fatalf("options: %d %s", shown.Code, shown.Body)
	}
	if got := fmt.Sprint(options.Staff); got != "[{lan-record lan false} {mia-record mia true} {local-record  true}]" {
		t.Errorf("staff the bot knows without a link: %s", got)
	}

	// The admin gives the Zalo to Bình, who has no staff record: the group list
	// names him, a 1:1 chat has nobody to serve. The change is dated.
	before := time.Now().Add(-time.Hour)
	if err := database.Model(&models.PersonalZaloIdentityLink{}).Where("target_id = ?", "mia-zalo").Update("verified_at", before).Error; err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("tenant_id", tenant) })
	router.PUT("/:channelId", PutPersonalZaloAccountOwners)
	res := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/mia-zalo", strings.NewReader(`{"account_owners":[{"account_external_id":"201","user_id":"binh"}],"staff_account":true}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("change of owner: %d %s", res.Code, res.Body)
	}
	if got := stops("551", "mia-zalo", "201", "chào bot"); got != http.StatusNoContent {
		t.Errorf("Bình without a staff record: %d", got)
	}
	if members, err = loadPersonalZaloCRMMemberIdentities(database, bot, []string{"551"}); err != nil || members["551"].Role != personalZaloStaffIdentity || members["551"].Name != "Bình" {
		t.Errorf("members %+v, error %v", members, err)
	}
	var link models.PersonalZaloIdentityLink
	if err := database.Take(&link, "target_id = ?", "mia-zalo").Error; err != nil || !link.VerifiedAt.After(before.Add(time.Minute)) {
		t.Errorf("link %+v, error %v", link, err)
	}

	// The channel signs in with another Zalo. A message from the old one, which
	// the gateway still knows by this channel, is not the new owner's.
	if err := database.Model(&models.Channel{}).Where("id = ?", "mia-zalo").Updates(map[string]any{"external_id": "209", "metadata": owned("209", "mia")}).Error; err != nil {
		t.Fatal(err)
	}
	stops("551", "mia-zalo", "201", "chào bot")
	if got := identity("551"); got.AgentType != "" {
		t.Errorf("the Zalo the channel had before is %+v", got)
	}
	stops("559", "mia-zalo", "209", "chào bot")
	if got := identity("559"); got.StaffUserID != "mia" {
		t.Errorf("the Zalo the channel has now is %+v", got)
	}
}
