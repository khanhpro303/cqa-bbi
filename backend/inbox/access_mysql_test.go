package inbox

import (
	"errors"
	"testing"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// becomes makes the fixture's channel one of another type, with metadata.
func (f *inboxFixture) becomes(channelType, account, metadata string) {
	f.Helper()
	if err := db.DB.Model(&models.Channel{}).Where("id = ?", f.conversation.ChannelID).
		Updates(map[string]any{"channel_type": channelType, "external_id": account, "metadata": metadata}).Error; err != nil {
		f.Fatal(err)
	}
	f.Routes[channelType] = f.route
}

func TestWhoMayWriteMySQL(t *testing.T) {
	const (
		answers = `{"messages":"rw","company_zalo":""}`
		company = `{"messages":"rw","company_zalo":"rw"}`
		reads   = `{"messages":"r","company_zalo":"rw"}`

		lansOwn     = `{"staff_account":true,"account_owners":[{"account_external_id":"100","user_id":"lan"}]}`
		lanInCharge = `{"chatbot_mode":"chatbot","account_owners":[{"account_external_id":"100","user_id":"lan"}]}`
		hasLeft     = `{"staff_account":true,"account_owners":[{"account_external_id":"100","user_id":"gone"}]}`
		another     = `{"staff_account":true,"account_owners":[{"account_external_id":"999","user_id":"lan"}]}`
		notYet      = `{"staff_account":true,"account_owners":[{"user_id":"lan"}]}`
	)
	f := newInbox(t)
	for _, c := range []struct {
		name                    string
		kind, account, metadata string
		role, permissions       string
		wantReason, wantAccount string
	}{
		{"another channel is not Zalo", "stub", "shop", "{}", "member", answers, "", ""},
		{"a Zalo OA without the right", "zalo_oa", "7", "{}", "member", answers, ReasonCompanyAccount, AccountCompany},
		{"a Zalo OA with the right", "zalo_oa", "7", "{}", "member", company, "", AccountCompany},
		{"the right alone does not answer customers", "zalo_oa", "7", "{}", "member", reads, ReasonNoPermission, AccountCompany},
		{"an admin", "zalo_oa", "7", "{}", "admin", "", "", AccountCompany},
		{"an unmarked account is the company's", "personal_zalo_import", "100", "{}", "member", answers, ReasonCompanyAccount, AccountCompany},
		{"being in charge of the bot does not make it theirs", "personal_zalo_import", "100", lanInCharge, "member", answers, ReasonCompanyAccount, AccountCompany},
		{"their own", "personal_zalo_import", "100", lansOwn, "member", answers, "", AccountMine},
		{"their own, only reading", "personal_zalo_import", "100", lansOwn, "member", reads, ReasonNoPermission, AccountMine},
		{"nobody's once its owner left", "personal_zalo_import", "100", hasLeft, "member", company, ReasonStaffAccount, AccountStaff},
		{"nor the workspace Owner's", "personal_zalo_import", "100", hasLeft, "owner", "", ReasonStaffAccount, AccountStaff},
		{"the owner of another account", "personal_zalo_import", "100", another, "member", company, ReasonStaffAccount, AccountStaff},
		{"an owner not tied to the account yet", "personal_zalo_import", "100", notYet, "member", company, ReasonStaffAccount, AccountStaff},
		{"an account not linked yet", "personal_zalo_import", "", lansOwn, "member", company, ReasonStaffAccount, AccountStaff},
	} {
		f.becomes(c.kind, c.account, c.metadata)
		f.member("lan", c.role, c.permissions)
		able, err := f.Ability(t.Context(), "lan", f.conversation)
		if err != nil || able.Reason != c.wantReason || able.Account != c.wantAccount || able.Allowed != (c.wantReason == "") {
			t.Errorf("%s: %+v %v", c.name, able, err)
		}
		_, err = f.Send(t.Context(), f.in)
		if closed := (CannotSend{}); c.wantReason == "" && err != nil || c.wantReason != "" && (!errors.As(err, &closed) || closed.Reason != c.wantReason) {
			t.Errorf("%s: sending = %v", c.name, err)
		}
		db.DB.Where("tenant_id = ?", f.in.TenantID).Delete(&models.InboxOutgoing{})
	}

	// Nobody else writes with it, whatever they may do in the workspace.
	f.becomes("personal_zalo_import", "100", lansOwn)
	f.member("lan", "member", answers)
	for role, permissions := range map[string]string{"owner": "", "admin": "", "member": company} {
		f.member("minh", role, permissions)
		if able, err := f.Ability(t.Context(), "minh", f.conversation); err != nil || able.Reason != ReasonStaffAccount || able.Account != AccountStaff {
			t.Errorf("a colleague (%s): %+v %v", role, able, err)
		}
	}
	if able, err := f.Ability(t.Context(), "stranger", f.conversation); err != nil || able.Allowed {
		t.Errorf("not a member: %+v %v", able, err)
	}
}

// What was allowed when it was written is not sent once it no longer is.
func TestAccessIsAskedAgainMySQL(t *testing.T) {
	const own = `{"staff_account":true,"account_owners":[{"account_external_id":"100","user_id":"lan"}]}`
	f := newInbox(t)
	f.becomes("personal_zalo_import", "100", "{}")
	f.member("lan", "member", `{"messages":"rw","company_zalo":"rw"}`)
	f.must(f.in)
	f.member("lan", "member", `{"messages":"rw","company_zalo":""}`)
	f.due()
	if row := f.rows()[0]; row.Status != Failed || row.Error != CodeNoPermission || len(f.route.got) != 0 || len(f.messages()) != 0 {
		t.Fatalf("the right was taken back: %+v, sent %d", row, len(f.route.got))
	}
	if _, err := f.Send(t.Context(), f.in); !errors.As(err, new(CannotSend)) {
		t.Errorf("sent again = %v", err)
	}
	// It becomes her own: the same message goes.
	f.becomes("personal_zalo_import", "100", own)
	f.must(f.in)
	// One whose fate is not known stays so: it may have arrived.
	second := f.in
	second.ClientID = "c2"
	f.must(second)
	db.DB.Model(&models.InboxOutgoing{}).Where("client_id = ?", "c2").Update("tried", true)
	f.becomes("personal_zalo_import", "100", `{"staff_account":true,"account_owners":[{"account_external_id":"100","user_id":"minh"}]}`)
	f.member("minh", "member", `{"messages":"rw"}`)
	f.due()
	for _, row := range f.rows() {
		want := map[string]string{"c1": Failed, "c2": Unknown}[row.ClientID]
		if row.Status != want || row.Error != CodeNoPermission {
			t.Errorf("another owner, %s: %s %s", row.ClientID, row.Status, row.Error)
		}
	}
	f.becomes("personal_zalo_import", "100", own)
	f.must(f.in)
	f.due()
	if len(f.route.got) != 1 || len(f.messages()) != 1 {
		t.Errorf("hers again: sent %d", len(f.route.got))
	}
}
