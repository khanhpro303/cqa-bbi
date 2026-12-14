package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestCampaignInternalDeliveryOAReceipt(t *testing.T) {
	rejection := &channels.ZaloAPIError{Code: -32, Message: "explicit rejection"}
	timeout := errors.New("response timed out")
	for _, test := range []struct {
		name          string
		id            string
		failure       error
		wantUncertain bool
	}{
		{name: "success", id: "receipt"},
		{name: "rejection is retryable", failure: rejection},
		{name: "timeout is ambiguous", failure: timeout, wantUncertain: true},
		{name: "missing receipt is ambiguous", wantUncertain: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			id, err := campaignInternalOAOutcome(test.id, test.failure)
			var uncertain *cloudifyorders.PersonalNoticeDeliveryUncertain
			if id != test.id || errors.As(err, &uncertain) != test.wantUncertain {
				t.Fatalf("receipt %q, error %v", id, err)
			}
			if test.failure != nil && !errors.Is(err, test.failure) {
				t.Fatalf("did not preserve provider error: %v", err)
			}
			if test.id != "" && err != nil {
				t.Fatalf("unexpected success error: %v", err)
			}
		})
	}
}

func TestCampaignInternalDeliveryChecksFrontierAndAliases(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}, &models.AIAgent{}, &models.AITeam{}, &models.AITeamMember{},
		&models.ZaloCustomer{}, &models.CRMGroup{}, &models.CRMGroupCustomerCode{}, &models.CRMGroupCustomer{}, &models.PersonalZaloInternbotRoster{}); err != nil {
		t.Fatal(err)
	}
	create := func(row any) {
		t.Helper()
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	const tenant = "tenant"
	createFacebookOAuthTenant(t, database, tenant)
	createFacebookOAuthTenant(t, database, "other")
	create(&models.AppSetting{ID: "enabled", TenantID: tenant, SettingKey: agents.EnabledSettingKey, ValuePlain: "true"})
	for _, id := range []string{"staff-team", "customer-team"} {
		create(&models.AITeam{ID: id, TenantID: tenant, Name: id, IsActive: true, Options: "{}"})
	}
	for _, audience := range []string{agents.AudienceStaff, agents.AudienceCustomer} {
		create(&models.AIAgent{ID: audience, TenantID: tenant, Key: audience, Name: audience, Audience: audience, IsActive: true, Tools: "[]", KnowledgeTags: "[]", Options: "{}"})
		create(&models.AITeamMember{TeamID: audience + "-team", AgentID: audience, TenantID: tenant, Enabled: true})
	}
	staffTeam, customerTeam := "staff-team", "customer-team"
	oa := models.Channel{ID: "oa", TenantID: tenant, Name: "Staff OA", ChannelType: "zalo_oa",
		ExternalID: "100", IsActive: true, AutoReplyEnabled: true, AITeamID: &staffTeam, CredentialsEncrypted: []byte("fixture"), Metadata: "{}"}
	public := models.Channel{ID: "public", TenantID: tenant, Name: "Public OA", ChannelType: "zalo_oa",
		ExternalID: "200", IsActive: true, AutoReplyEnabled: true, AITeamID: &customerTeam, CredentialsEncrypted: []byte("fixture"), Metadata: "{}"}
	personal := models.Channel{ID: "personal", TenantID: tenant, Name: "Staff Zalo", ChannelType: "personal_zalo_import",
		ExternalID: "300", IsActive: true, PersonalZaloAutoReplyEnabled: true, AITeamID: &staffTeam, CredentialsEncrypted: []byte("fixture"), Metadata: "{}"}
	otherOA := models.Channel{ID: "other-oa", TenantID: "other", Name: "Other OA", ChannelType: "zalo_oa",
		ExternalID: "400", IsActive: true, CredentialsEncrypted: []byte("fixture"), Metadata: "{}"}
	for _, channel := range []*models.Channel{&oa, &public, &personal, &otherOA} {
		create(channel)
	}
	for _, group := range []models.CRMGroup{
		{ID: "oa-staff", TenantID: tenant, ChannelID: oa.ID, Name: "Staff OA", ZaloGroupID: "601"},
		{ID: "oa-customer-alias", TenantID: tenant, ChannelID: oa.ID, Name: "Alias", ZaloGroupID: "602"},
		{ID: "public-customer-alias", TenantID: tenant, ChannelID: public.ID, Name: "Customer linkage", ZaloGroupID: "602"},
		{ID: "personal-customer-alias", TenantID: tenant, ChannelID: public.ID, Name: "Customer code", ZaloGroupID: "702"},
		{ID: "other-tenant-alias", TenantID: "other", ChannelID: otherOA.ID, Name: "Other tenant", ZaloGroupID: "701", CustomerCode: "OTHER"},
	} {
		create(&group)
	}
	create(&models.ZaloCustomer{ID: "customer", TenantID: tenant, ZaloUserID: "900", Name: "Customer"})
	create(&models.CRMGroupCustomer{GroupID: "public-customer-alias", ZaloCustomerID: "customer"})
	create(&models.CRMGroupCustomerCode{ID: "customer-code", TenantID: tenant, GroupID: "personal-customer-alias", CustomerCode: "CUSTOMER"})
	create(&models.PersonalZaloInternbotRoster{ChannelID: personal.ID, AccountExternalID: personal.ExternalID, CapturedAt: time.Now().UTC(),
		Groups: `[{"id":"701","name":"Staff"},{"id":"702","name":"Linked customer"}]`})

	assert := func(channel models.Channel, groupID string, want bool) {
		t.Helper()
		got, err := ValidateCampaignInternalDeliveryTarget(t.Context(), channel, groupID)
		if err != nil || got != want {
			t.Errorf("target %s/%s = %v, %v; want %v", channel.ID, groupID, got, err, want)
		}
	}
	assert(oa, "601", true)
	assert(oa, "602", false)
	assert(public, "601", false)
	assert(personal, "701", true)
	assert(personal, "702", false)
	assert(personal, "703", false)
	for _, lane := range []struct {
		channel models.Channel
		want    string
	}{{oa, "601"}, {personal, "701"}} {
		options, err := campaignInternalDeliveryGroups(t.Context(), lane.channel)
		if err != nil || len(options) != 1 || options[0].ID != lane.want {
			t.Errorf("options for %s = %+v, %v; want only %s", lane.channel.ID, options, err, lane.want)
		}
	}

	for _, test := range []struct {
		role string
		want int
	}{{"member", 1}, {"admin", 2}} {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
		c.Set("tenant_id", tenant)
		c.Set("tenant_role", test.role)
		GetCampaignInternalDeliveryOptions(c)
		var response struct {
			Channels []campaignInternalDeliveryChannelOption
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &response); recorder.Code != http.StatusOK || err != nil || len(response.Channels) != test.want {
			t.Fatalf("role %q options = %d %s, parse error %v", test.role, recorder.Code, recorder.Body.String(), err)
		}
		if test.role == "member" && response.Channels[0].ID != oa.ID {
			t.Fatalf("CRM member received personal roster: %+v", response.Channels)
		}
	}

	master := models.AppSetting{ID: "master", TenantID: tenant, SettingKey: "chatbot_active", ValuePlain: "false"}
	create(&master)
	assert(oa, "601", false)
	if err := database.Model(&master).Update("value_plain", "true").Error; err != nil {
		t.Fatal(err)
	}
	assert(oa, "601", true)

	// Once the same frontier can answer customers, the staff group loses
	// eligibility even though the staff agent and destination still exist.
	create(&models.AITeamMember{TeamID: staffTeam, AgentID: agents.AudienceCustomer, TenantID: tenant, Enabled: true})
	assert(oa, "601", false)
	assert(personal, "701", false)
	if _, err := NewCampaignInternalDeliverySender(nil)(t.Context(), oa, "601", "delivery", "Bảng kê mới"); !errors.Is(err, cloudifyorders.ErrInternalDeliveryDestination) {
		t.Fatalf("send must recheck the now-public frontier before using the transport: %v", err)
	}
}
