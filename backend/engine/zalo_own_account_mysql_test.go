package engine

import (
	"fmt"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// A staff member writes to the company's bot from their own Zalo, which is a
// channel of the workspace that an admin marked as theirs. The bot sees it under
// a number of its own. They are that person, in a group and in a 1:1 chat, for
// as long as the admin's word holds; they are never a customer.
func TestStaffWritingFromTheirOwnZaloMySQL(t *testing.T) {
	tenant := connectAIUsageMySQL(t)
	real := db.DB
	tx := real.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	db.DB = tx
	defer func() { tx.Rollback(); db.DB = real }()
	ctx, now := t.Context(), time.Now()
	// Lists and reports read everyone at once; the bots ask about one person.
	sameInLists := func(when string, ch models.Channel, senders ...string) {
		t.Helper()
		listed, err := db.LoadCompanyZalos(tx, tenant)
		if err != nil {
			t.Fatal(err)
		}
		for _, sender := range senders {
			if one, err := IsCompanyZaloSender(ctx, ch, sender); err != nil || listed.Has(ch.ID, sender) != one {
				t.Errorf("%s: in lists %v, for the bot %v, error %v", when, listed.Has(ch.ID, sender), one, err)
			}
		}
	}
	create := func(rows ...any) {
		t.Helper()
		for _, row := range rows {
			if err := tx.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	set := func(model any, id, column string, value any) {
		t.Helper()
		if err := tx.Model(model).Where("id = ?", id).Update(column, value).Error; err != nil {
			t.Fatal(err)
		}
	}
	create(&models.Tenant{ID: tenant, Name: "Test", Slug: tenant, Settings: "{}"})
	const personal = "personal_zalo_import"
	channel := func(kind, metadata string) models.Channel {
		t.Helper()
		ch := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: kind, ExternalID: pkg.NewUUID(), IsActive: true,
			Name: "channel", Metadata: metadata, CredentialsEncrypted: []byte("test")}
		create(&ch)
		return ch
	}
	member := func(name string) string {
		t.Helper()
		id := pkg.NewUUID()
		create(&models.User{ID: id, Name: name, Email: id + "@example.test"}, &models.UserTenant{TenantID: tenant, UserID: id, Role: "member"})
		return id
	}
	record := func(ch models.Channel, user, name string) string {
		t.Helper()
		id := pkg.NewUUID()
		create(&models.ZaloWhitelist{ID: id, TenantID: tenant, ChannelID: ch.ID, ZaloUserID: pkg.NewUUID(), UserID: user, Name: name, Status: "active"})
		return id
	}
	bot, oa, secondOA := channel(personal, `{"chatbot_mode":"chatbot"}`), channel("zalo_oa", "{}"), channel("zalo_oa", "{}")
	ownedBy := func(account, user string) string {
		return fmt.Sprintf(`{"staff_account":true,"account_owners":[{"account_external_id":%q,"user_id":%q}]}`, account, user)
	}
	// ownZalo is a staff member's own Zalo, and the number the bot sees it as.
	ownZalo := func(user string) (models.Channel, string) {
		t.Helper()
		ch := channel(personal, `{"staff_account":true}`)
		if user != "" {
			ch.Metadata = ownedBy(ch.ExternalID, user)
			set(&models.Channel{}, ch.ID, "metadata", ch.Metadata)
		}
		sender := pkg.NewUUID()
		create(&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: bot.ID, AccountExternalID: bot.ExternalID, SenderID: &sender,
			Kind: models.PersonalZaloSiblingIdentity, TargetID: ch.ID, TargetAccountID: ch.ExternalID, VerifiedAt: &now, ExpiresAt: now})
		return ch, sender
	}

	mia, binh, former := member("Mia"), member("Bình"), pkg.NewUUID()
	miaRecord := record(oa, mia, "Mia")
	record(secondOA, mia, "Mia") // Staff of two OAs are one person all the same.
	miaZalo, miaSender := ownZalo(mia)
	_, binhSender := ownZalo(binh) // Bình has a CQA account and no staff record.
	_, nobodys := ownZalo("")
	_, formers := ownZalo(former)

	customers := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: bot.ID, Name: "Đại lý", ZaloGroupID: pkg.NewUUID(), CustomerCode: "S001"}
	internal := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: bot.ID, Name: "Nội bộ", ZaloGroupID: pkg.NewUUID(), BotInternal: true}
	create(&customers, &internal)
	inGroup := func(what string, group models.CRMGroup, sender string, allowed, staff bool) ZaloGroupAccess {
		t.Helper()
		got, err := ResolveZaloGroupAccess(ctx, bot, group.ZaloGroupID, sender)
		if err != nil || got.Allowed != allowed || (allowed && got.Staff != staff) {
			t.Errorf("%s: %+v, error %v, want allowed=%v staff=%v", what, got, err, allowed, staff)
		}
		return got
	}
	direct := func(what, sender string, known bool, user string, ours bool) ZaloStaff {
		t.Helper()
		got, err := ResolveZaloStaff(ctx, bot, sender)
		if err != nil || got.Known() != known || got.UserID != user || got.Ours != ours {
			t.Errorf("%s: known=%v user=%q ours=%v error %v, want %v %q %v", what, got.Known(), got.UserID, got.Ours, err, known, user, ours)
		}
		return got
	}

	// Staff the group is not known to have are not served, and are no customer.
	for who, sender := range map[string]string{"Mia": miaSender, "Bình": binhSender, "nobody's Zalo": nobodys, "a former member": formers} {
		inGroup("customer group, "+who, customers, sender, false, false)
		if ours, err := IsCompanyZaloSender(ctx, bot, sender); err != nil || !ours {
			t.Errorf("history label of %s: company=%v, error %v", who, ours, err)
		}
	}
	sameInLists("from the start", bot, miaSender, binhSender, nobodys, formers, "customer", "")
	for _, sender := range []string{miaSender, binhSender, nobodys, formers} {
		create(&models.CRMGroupZaloMember{GroupID: customers.ID, SenderID: sender, ZaloGroupID: customers.ZaloGroupID, AccountExternalID: bot.ExternalID, ChannelID: bot.ID, Name: "x"})
	}
	inGroup("customer group, Mia in it", customers, miaSender, true, true)
	inGroup("customer group, Bình in it", customers, binhSender, true, true)
	inGroup("customer group, nobody's Zalo in it", customers, nobodys, false, false)
	inGroup("customer group, a former member in it", customers, formers, false, false)
	inGroup("customer group, the customer", customers, "customer", true, false)
	inGroup("internal group, Mia", internal, miaSender, true, true)
	inGroup("internal group, nobody's Zalo", internal, nobodys, false, false)

	// 1:1 takes a staff record; without one there is nobody to serve.
	if got := direct("Mia", miaSender, true, mia, false); got.Record.Name != "Mia" {
		t.Errorf("Mia's record = %+v", got.Record)
	}
	direct("Bình, no staff record", binhSender, false, "", true)
	direct("nobody's Zalo", nobodys, false, "", true)
	direct("a former member", formers, false, "", true)
	direct("a stranger", "customer", false, "", false)
	if name, err := ResolveZaloSender(ctx, bot, miaSender, customers.ZaloGroupID); err != nil || !name.Staff || name.Name != "Mia" {
		t.Errorf("notices call Mia %+v, error %v", name, err)
	}

	// The admin's word holds until it is taken back.
	access := inGroup("before the change", customers, miaSender, true, true)
	set(&models.Channel{}, miaZalo.ID, "metadata", ownedBy(miaZalo.ExternalID, former))
	inGroup("the owner left", customers, miaSender, false, false)
	if same, err := access.StillMatches(ctx, bot, customers.ZaloGroupID, miaSender); err != nil || same {
		t.Errorf("a turn of the former owner still counts: %v, error %v", same, err)
	}
	set(&models.Channel{}, miaZalo.ID, "metadata", ownedBy(miaZalo.ExternalID, mia))
	if err := tx.Model(&models.ZaloWhitelist{}).Where("user_id = ?", mia).Update("status", "disabled").Error; err != nil {
		t.Fatal(err)
	}
	direct("Mia, taken off the staff list", miaSender, false, "", true)
	// Nor is she served in a group then, though her Zalo is still no customer's.
	inGroup("customer group, Mia taken off the staff list", customers, miaSender, false, false)
	inGroup("internal group, Mia taken off the staff list", internal, miaSender, false, false)
	inGroup("internal group, Bình never on it", internal, binhSender, true, true)
	sameInLists("off the staff list", bot, miaSender, binhSender)
	set(&models.ZaloWhitelist{}, miaRecord, "status", "active")
	direct("Mia, back on it", miaSender, true, mia, false)

	// Someone linked the Zalo by hand: that says who it is.
	linked := record(oa, binh, "Bình")
	create(&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: bot.ID, AccountExternalID: bot.ExternalID, SenderID: &miaSender,
		Kind: "staff", TargetID: linked, VerifiedAt: &now, ExpiresAt: now})
	if got := direct("linked to Bình by hand", miaSender, true, binh, false); got.Record.ID != linked {
		t.Errorf("record = %s, want %s", got.Record.ID, linked)
	}
	if err := tx.Where("kind = ?", "staff").Where("tenant_id = ?", tenant).Delete(&models.PersonalZaloIdentityLink{}).Error; err != nil {
		t.Fatal(err)
	}

	// The channel signs in with another Zalo, and an admin names Bình as its
	// owner. The number the bot knew is still Mia's old Zalo, not Bình's.
	other := pkg.NewUUID()
	set(&models.Channel{}, miaZalo.ID, "external_id", other)
	set(&models.Channel{}, miaZalo.ID, "metadata", ownedBy(other, binh))
	direct("the account the channel had before", miaSender, false, "", false)
	inGroup("the account the channel had before", customers, miaSender, true, false)
	sameInLists("the account the channel had before", bot, miaSender, binhSender)

	// Staff of an OA, by a record of it or by an older one that names no channel;
	// and an account the bot's own channel had, by its owner.
	sender := func(id string) (peer string) {
		t.Helper()
		if err := tx.Model(&models.ZaloWhitelist{}).Where("id = ?", id).Pluck("zalo_user_id", &peer).Error; err != nil {
			t.Fatal(err)
		}
		return peer
	}
	anywhere := record(oa, mia, "Mia")
	set(&models.ZaloWhitelist{}, anywhere, "channel_id", nil)
	bot.Metadata = fmt.Sprintf(`{"chatbot_mode":"chatbot","account_owners":[{"account_external_id":"old","user_id":%q},{"account_external_id":"gone","user_id":%q}]}`, mia, former)
	set(&models.Channel{}, bot.ID, "metadata", bot.Metadata)
	for name, ch := range map[string]models.Channel{"the bot": bot, "the OA": oa, "the second OA": secondOA} {
		sameInLists("staff records on "+name, ch, sender(miaRecord), sender(anywhere), sender(linked), "old", "gone")
	}
	listed, err := db.LoadCompanyZalos(tx, tenant)
	if err != nil || listed[db.ZaloPlace{ChannelID: oa.ID, Number: sender(linked)}] != binh || listed[db.ZaloPlace{ChannelID: bot.ID, Number: "old"}] != mia {
		t.Errorf("who is behind the Zalos: %v, error %v", listed, err)
	}
}
