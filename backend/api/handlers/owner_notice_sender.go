package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/crmowners"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

// ownerNoticeSender delivers the private "[THÔNG BÁO TỰ ĐỘNG]" order notice
// to a CRM group's owner. It tries the channel of the owner's group first,
// then the owner's other verified channel for approved customers. A guest
// only has the explicitly selected group's route. An Internbot account never messages
// customers: its supervisors get the notice as a draft. When nobody can
// reach the owner, the channel's handover recipient (the same staff group or
// person that gets handover and AI failure alerts) gets the notice to send
// by hand.
type ownerNoticeSender struct {
	cfg      *config.Config
	database *gorm.DB
	drafts   *personalZaloOrderDraftSender
	now      func() time.Time
}

// NewOwnerNoticeSender builds the sender the Cloudify order watcher uses.
func NewOwnerNoticeSender(cfg *config.Config) cloudifyorders.OwnerNoticeSender {
	return &ownerNoticeSender{cfg: cfg, database: db.DB, drafts: &personalZaloOrderDraftSender{cfg: cfg, database: db.DB}, now: time.Now}
}

// ownerRoute is one way to reach an owner.
type ownerRoute struct {
	name string
	send func(ctx context.Context) error
}

func (s *ownerNoticeSender) SendOwnerNotice(ctx context.Context, target cloudifyorders.OwnerTarget, notice cloudifyorders.OwnerNotice) (string, error) {
	var customer models.ZaloCustomer
	if !target.Guest {
		if err := s.database.WithContext(ctx).Where("tenant_id = ? AND id = ? AND status = ?", notice.TenantID, target.CustomerID, crmowners.Approved).
			Take(&customer).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return "", cloudifyorders.ErrOwnerUnreachable
			}
			return "", err
		}
	}
	groupChannels, err := s.groupChannels(ctx, notice.TenantID, target)
	if err != nil {
		return "", err
	}
	routes, internbot := s.routes(ctx, notice, target, customer, groupChannels)
	var reasons []string
	for _, route := range routes {
		err := route.send(ctx)
		if err == nil {
			return route.name, nil
		}
		log.Printf("[owner-notice] event %s owner %s via %s: %v", notice.EventID, target.CustomerID, route.name, err)
		reasons = append(reasons, ownerRouteReason(route.name, err))
	}
	if internbot && len(routes) > 0 {
		// The supervisors could not get the draft; retry later rather than
		// bypass the Internbot account's supervision.
		return "", fmt.Errorf("internbot supervisor draft: %s", strings.Join(reasons, "; "))
	}
	if len(reasons) == 0 {
		reasons = append(reasons, "chủ nhóm chưa có kênh Zalo khả dụng để nhắn riêng")
	}
	if err := s.alertStaff(ctx, notice, target, groupChannels, strings.Join(reasons, "; ")); err != nil {
		log.Printf("[owner-notice] event %s owner %s: staff fallback failed: %v", notice.EventID, target.CustomerID, err)
		return "", cloudifyorders.ErrOwnerUnreachable
	}
	return cloudifyorders.OwnerRouteStaff, nil
}

// groupChannels loads the active channel of each of the owner's groups, in
// the target's group order.
func (s *ownerNoticeSender) groupChannels(ctx context.Context, tenantID string, target cloudifyorders.OwnerTarget) ([]models.Channel, error) {
	var ids []string
	seen := map[string]bool{}
	for _, g := range target.Groups {
		if id := strings.TrimSpace(g.ChannelID); id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	var rows []models.Channel
	if err := s.database.WithContext(ctx).Where("tenant_id = ? AND id IN ? AND is_active = ?", tenantID, ids, true).Find(&rows).Error; err != nil {
		return nil, err
	}
	byID := make(map[string]models.Channel, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	out := make([]models.Channel, 0, len(rows))
	for _, id := range ids {
		if row, ok := byID[id]; ok {
			out = append(out, row)
		}
	}
	return out, nil
}

// routes lists the ways to reach the owner, best first. internbot reports
// that the owner's groups are all served by Internbot accounts: then only
// supervisor drafts are listed.
func (s *ownerNoticeSender) routes(ctx context.Context, notice cloudifyorders.OwnerNotice, target cloudifyorders.OwnerTarget,
	customer models.ZaloCustomer, groupChannels []models.Channel) ([]ownerRoute, bool) {
	var direct, drafts []ownerRoute
	seen := map[string]bool{}
	addOA := func(channel models.Channel) {
		if seen["oa:"+channel.ID] || strings.TrimSpace(customer.ZaloUserID) == "" ||
			(customer.ZaloOAChannelID != "" && (customer.ZaloOAChannelID != channel.ID || customer.ZaloOAAccountID != channel.ExternalID)) {
			return
		}
		seen["oa:"+channel.ID] = true
		direct = append(direct, ownerRoute{name: cloudifyorders.OwnerRouteOA, send: func(ctx context.Context) error {
			return s.sendOA(ctx, channel, customer.ZaloUserID, notice)
		}})
	}
	addPersonal := func(channel models.Channel) {
		if seen["pz:"+channel.ID] {
			return
		}
		seen["pz:"+channel.ID] = true
		userID, ok := s.personalZaloSender(ctx, channel, customer.ID)
		if !ok {
			return
		}
		direct = append(direct, ownerRoute{name: cloudifyorders.OwnerRoutePersonalZalo, send: func(ctx context.Context) error {
			return s.sendPersonalZalo(ctx, channel, userID, notice)
		}})
	}
	for _, channel := range groupChannels {
		switch channel.ChannelType {
		case "zalo_oa":
			if !target.Guest {
				addOA(channel)
			}
		case "personal_zalo_import":
			mode, err := decodePersonalZaloInternbotConfig(channel.Metadata)
			if err != nil {
				continue
			}
			if mode.Mode == personalZaloInternbotMode {
				if eligiblePersonalZaloOrderDraftChannel(channel, mode, s.now()) && !seen["ib:"+channel.ID] {
					seen["ib:"+channel.ID] = true
					recipient := cloudifyorders.InternbotDraftRecipient{
						ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
						GroupID: mode.SupervisorGroupID, ConfigVersion: mode.Version,
					}
					drafts = append(drafts, ownerRoute{name: cloudifyorders.OwnerRouteInternbotDraft, send: func(ctx context.Context) error {
						return s.sendInternbotDraft(ctx, recipient, target, notice)
					}})
				}
				continue
			}
			if !target.Guest {
				addPersonal(channel)
			}
		}
	}
	if target.Guest {
		for _, channel := range groupChannels {
			for _, group := range target.Groups {
				guest := group.Guest
				if group.ChannelID != channel.ID || !ownerGuestChannelAvailable(channel, guest) {
					continue
				}
				database := s.database.WithContext(ctx)
				var crmGroup models.CRMGroup
				if err := database.Take(&crmGroup, "id = ? AND tenant_id = ? AND channel_id = ? AND zalo_group_id = ?",
					group.ID, notice.TenantID, channel.ID, guest.ZaloGroupID).Error; err != nil ||
					!refreshCRMGroupOwnerRoster(ctx, s.cfg, database, crmGroup, channel) {
					continue
				}
				members, err := db.CRMGroupOwnerRoster(database, notice.TenantID, group.ID)
				if err != nil || !crmowners.GuestInRoster(guest, members) {
					continue
				}
				if channel.ChannelType == "zalo_oa" {
					return []ownerRoute{{name: cloudifyorders.OwnerRouteOA, send: func(ctx context.Context) error {
						return s.sendOA(ctx, channel, guest.SenderID, notice)
					}}}, false
				}
				return []ownerRoute{{name: cloudifyorders.OwnerRoutePersonalZalo, send: func(ctx context.Context) error {
					return s.sendPersonalZalo(ctx, channel, guest.SenderID, notice)
				}}}, false
			}
		}
		return drafts, len(drafts) > 0
	}
	if len(direct) == 0 && len(drafts) > 0 {
		return drafts, true
	}
	// The owner's other verified channels: any Chatbot personal Zalo account
	// they verified on, then the tenant's Zalo OA.
	var others []models.Channel
	_ = s.database.WithContext(ctx).Where("tenant_id = ? AND is_active = ? AND channel_type IN ?", notice.TenantID, true,
		[]string{"personal_zalo_import", "zalo_oa"}).Order("channel_type DESC, id").Find(&others).Error
	var oaChannels []models.Channel
	for _, channel := range others {
		switch channel.ChannelType {
		case "personal_zalo_import":
			if mode, err := decodePersonalZaloInternbotConfig(channel.Metadata); err == nil && mode.Mode != personalZaloInternbotMode {
				addPersonal(channel)
			}
		case "zalo_oa":
			oaChannels = append(oaChannels, channel)
		}
	}
	// A follower ID belongs to one OA: with several OAs only the group's own
	// OA (tried above) can reach the owner.
	if len(oaChannels) == 1 {
		addOA(oaChannels[0])
	}
	return direct, false
}

func ownerGuestChannelAvailable(channel models.Channel, guest models.GroupOwnerGuest) bool {
	if !channel.IsActive || channel.ID != guest.ChannelID || channel.ExternalID != guest.AccountExternalID ||
		!personalZaloUIDPattern.MatchString(guest.SenderID) || guest.SenderID == channel.ExternalID {
		return false
	}
	if channel.ChannelType == "zalo_oa" {
		return true
	}
	mode, err := decodePersonalZaloInternbotConfig(channel.Metadata)
	return channel.ChannelType == "personal_zalo_import" && channel.PersonalZaloAutoReplyEnabled &&
		personalZaloUIDPattern.MatchString(channel.ExternalID) && err == nil && mode.Mode != personalZaloInternbotMode
}

// personalZaloSender returns the owner's personal Zalo ID on this account,
// when they verified there, and the account runs the Chatbot.
func (s *ownerNoticeSender) personalZaloSender(ctx context.Context, channel models.Channel, customerID string) (string, bool) {
	mode, err := decodePersonalZaloInternbotConfig(channel.Metadata)
	if err != nil || mode.Mode == personalZaloInternbotMode || !channel.PersonalZaloAutoReplyEnabled ||
		!personalZaloUIDPattern.MatchString(channel.ExternalID) {
		return "", false
	}
	var link models.PersonalZaloIdentityLink
	err = s.database.WithContext(ctx).
		Where("tenant_id = ? AND channel_id = ? AND account_external_id = ? AND kind = ? AND target_id = ?",
			channel.TenantID, channel.ID, channel.ExternalID, personalZaloCustomerIdentity, customerID).
		Where("verified_at IS NOT NULL AND sender_id IS NOT NULL").
		Order("verified_at DESC").Take(&link).Error
	if err != nil || link.SenderID == nil || !personalZaloUIDPattern.MatchString(*link.SenderID) || *link.SenderID == channel.ExternalID {
		return "", false
	}
	return *link.SenderID, true
}

func ownerStepID(deliveryID, route, channelID string, step int) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%s:%d", deliveryID, route, channelID, step))))
}

func ownerPageCaption(notice cloudifyorders.OwnerNotice, page, total int) string {
	caption := cloudifyorders.OwnerNoticePrefix + " Phiếu xác nhận đơn " + notice.OrderCode
	if total > 1 {
		caption += fmt.Sprintf(" · Trang %d/%d", page, total)
	}
	return caption
}

// sendPersonalZalo sends the notice 1:1 through the personal Zalo gateway.
// Each part has its own delivery id, so a retry never sends a part twice.
func (s *ownerNoticeSender) sendPersonalZalo(ctx context.Context, channel models.Channel, userID string, notice cloudifyorders.OwnerNotice) error {
	if strings.TrimSpace(s.cfg.PersonalZaloGatewayBaseURL) == "" {
		return errors.New("personal Zalo gateway is not configured")
	}
	settings, err := loadPersonalZaloChatbotSettings(ctx, channel.TenantID, "chatbot_active")
	if err != nil || !personalZaloChatbotMasterEnabled(settings) {
		return errors.New("chatbot is off")
	}
	accounts, err := listPersonalZaloGatewayAccountsContext(ctx, s.cfg.PersonalZaloGatewayBaseURL)
	if err != nil {
		return err
	}
	account := findPersonalZaloGatewayAccount(accounts, channel.TenantID, channel.ID)
	if account == nil || account.ID == "" || account.AccountExternalID != channel.ExternalID || account.ZaloUID != channel.ExternalID {
		return errors.New("personal Zalo account is not bound")
	}
	if account.Status != "connected" {
		return errPersonalZaloGatewayDisconnected
	}
	base := "/api/v1/accounts/" + url.PathEscape(account.ID) + "/orders/"
	text := notice.Text
	if len([]rune(text)) > personalZaloNoticeMaxChars {
		text = string([]rune(text)[:personalZaloNoticeMaxChars])
	}
	stepID := ownerStepID(notice.DeliveryID, "pz", channel.ID, 0)
	if err := postPersonalZaloOrderDraft(ctx, s.cfg.PersonalZaloGatewayBaseURL, base+"notice", map[string]string{
		"tenantId": channel.TenantID, "channelId": channel.ID, "accountExternalId": channel.ExternalID,
		"userId": userID, "deliveryId": stepID, "text": strings.TrimSpace(text),
	}, s.ownerNoticeRecorder(ctx, channel, userID, stepID)); err != nil {
		return err
	}
	for i, page := range notice.Pages {
		stepID := ownerStepID(notice.DeliveryID, "pz", channel.ID, i+1)
		if err := postPersonalZaloOrderDraft(ctx, s.cfg.PersonalZaloGatewayBaseURL, base+"receipt", map[string]string{
			"tenantId": channel.TenantID, "channelId": channel.ID, "accountExternalId": channel.ExternalID,
			"userId": userID, "deliveryId": stepID,
			"filename": page.Filename, "imageBase64": base64.StdEncoding.EncodeToString(page.PNG),
			"caption": ownerPageCaption(notice, i+1, len(notice.Pages)),
		}, s.ownerNoticeRecorder(ctx, channel, userID, stepID)); err != nil {
			// The owner has the text; staff send the receipt by hand.
			s.alertMissingPages(ctx, channel, notice, fmt.Sprintf("Zalo cá nhân chưa gửi được phiếu QR: %v", err))
			return nil
		}
	}
	return nil
}

// sendInternbotDraft gives an Internbot account's supervisors the notice to
// forward to the owner by hand.
func (s *ownerNoticeSender) sendInternbotDraft(ctx context.Context, recipient cloudifyorders.InternbotDraftRecipient, target cloudifyorders.OwnerTarget, notice cloudifyorders.OwnerNotice) error {
	heading := fmt.Sprintf("[Internbot] BẢN NHÁP GỬI RIÊNG CHỦ NHÓM · %s · nhóm %s\nNhân viên gửi riêng (1:1) cho chủ nhóm nội dung dưới đây và phiếu có mã QR, không gửi vào nhóm.\n\n",
		target.CustomerName, target.GroupNames())
	now := s.now()
	if err := s.drafts.SendNotice(ctx, notice.TenantID, notice.CustomerMA, now, recipient,
		ownerStepID(notice.DeliveryID, "ib", recipient.ChannelID, 0), heading+firstNonEmpty(notice.StaffText, notice.Text)); err != nil {
		return err
	}
	for i, page := range notice.Pages {
		caption := fmt.Sprintf("[Internbot] PHIẾU GỬI RIÊNG CHỦ NHÓM %s · %s", target.CustomerName, notice.OrderCode)
		if len(notice.Pages) > 1 {
			caption += fmt.Sprintf(" · Trang %d/%d", i+1, len(notice.Pages))
		}
		if err := s.drafts.SendPage(ctx, notice.TenantID, notice.CustomerMA, now, recipient,
			ownerStepID(notice.DeliveryID, "ib", recipient.ChannelID, i+1), page.Filename, page.PNG, caption); err != nil {
			return err
		}
	}
	return nil
}

func oaAdapterFor(cfg *config.Config, channel models.Channel, expectedOAID ...string) (*channels.ZaloOAAdapter, error) {
	raw, err := pkg.Decrypt(channel.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		return nil, fmt.Errorf("decrypt OA credentials: %w", err)
	}
	var credentials channels.ZaloOACredentials
	if err := json.Unmarshal(raw, &credentials); err != nil {
		return nil, fmt.Errorf("invalid OA credentials: %w", err)
	}
	if len(expectedOAID) > 0 && expectedOAID[0] != "" && credentials.OAId != "" && credentials.OAId != expectedOAID[0] {
		return nil, errors.New("owner notice OA account binding changed")
	}
	adapter := zalotoken.NewAdapter(channel.ID, credentials, cfg.EncryptionKey)
	adapter.SetSentObserver(nil)
	return adapter, nil
}

// sendOA sends the notice as an OA customer-support message. Zalo refuses it
// when the owner has not talked to the OA recently: the caller then tries
// the next route, and finally staff.
func (s *ownerNoticeSender) sendOA(ctx context.Context, channel models.Channel, userID string, notice cloudifyorders.OwnerNotice) error {
	adapter, err := oaAdapterFor(s.cfg, channel, channel.ExternalID)
	if err != nil {
		return err
	}
	step := 0
	adapter.SetSentObserver(func(ctx context.Context, message channels.SentMessage) {
		id := ownerStepID(notice.DeliveryID, "oa", channel.ID, step)
		s.ownerNoticeRecorder(ctx, channel, userID, id)(message.MessageID)
		step++
	})
	if err := adapter.SendTextMessage(ctx, userID, notice.Text); err != nil {
		return err
	}
	for i, page := range notice.Pages {
		attachment, err := adapter.UploadGroupImage(ctx, page.PNG, page.Filename)
		if err == nil {
			err = adapter.SendDirectImage(ctx, userID, attachment)
		}
		if err != nil {
			s.alertMissingPages(ctx, channel, notice, fmt.Sprintf("Zalo OA chưa gửi được phiếu QR trang %d: %v", i+1, err))
			return nil
		}
	}
	return nil
}

func (s *ownerNoticeSender) ownerNoticeRecorder(ctx context.Context, channel models.Channel, userID, stepID string) func(string) {
	return func(messageID string) {
		writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if err := cloudifyorders.RecordOwnerNoticeMessage(writeCtx, s.database, channel, userID, stepID, messageID, s.now()); err != nil {
			log.Printf("[owner-notice] could not save message reference on channel %s: %v", channel.ID, err)
		}
	}
}

// staffDestination resolves the handover recipient of the first group
// channel that has one: an internal CRM group or a staff member, both
// reached through a Zalo OA.
func (s *ownerNoticeSender) staffDestination(ctx context.Context, groupChannels []models.Channel) (personalZaloHandoverDestination, error) {
	for _, channel := range groupChannels {
		var metadata struct {
			StaffID string `json:"personal_zalo_handover_staff_id"`
		}
		_ = json.Unmarshal([]byte(channel.Metadata), &metadata)
		groupID, staffID := engine.ParseHandoverAlertGroupID(channel.Metadata), ""
		if groupID == "" && channel.ChannelType == "personal_zalo_import" {
			staffID = strings.TrimSpace(metadata.StaffID)
		}
		if groupID == "" && staffID == "" {
			continue
		}
		if target, err := resolvePersonalZaloHandoverDestination(ctx, channel.TenantID, groupID, staffID); err == nil {
			return target, nil
		}
	}
	return personalZaloHandoverDestination{}, errors.New("no handover recipient configured on the group's channel")
}

func (s *ownerNoticeSender) sendToStaff(ctx context.Context, destination personalZaloHandoverDestination, text string, pages []cloudifyorders.OwnerNoticePage) error {
	adapter, err := oaAdapterFor(s.cfg, destination.channel)
	if err != nil {
		return err
	}
	if destination.isGroup {
		err = adapter.SendGroupMessage(ctx, destination.id, text)
	} else {
		err = adapter.SendTextMessage(ctx, destination.id, text)
	}
	if err != nil {
		return err
	}
	for _, page := range pages {
		attachment, err := adapter.UploadGroupImage(ctx, page.PNG, page.Filename)
		if err != nil {
			return err
		}
		if destination.isGroup {
			err = adapter.SendGroupImage(ctx, destination.id, attachment)
		} else {
			err = adapter.SendDirectImage(ctx, destination.id, attachment)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// alertStaff is the handover fallback: staff get the notice and the receipt
// to send to the owner themselves.
func (s *ownerNoticeSender) alertStaff(ctx context.Context, notice cloudifyorders.OwnerNotice, target cloudifyorders.OwnerTarget, groupChannels []models.Channel, reason string) error {
	destination, err := s.staffDestination(ctx, groupChannels)
	if err != nil {
		return err
	}
	text := fmt.Sprintf("⚠️ Chưa gửi được tin riêng cho chủ nhóm\nChủ nhóm: %s\nNhóm: %s\nĐơn: %s · KH %s\nLý do: %s\nNhân viên gửi riêng giúp chủ nhóm nội dung dưới đây (kèm phiếu có mã QR nếu có), không gửi vào nhóm.\n\n%s",
		target.CustomerName, target.GroupNames(), notice.OrderCode, notice.CustomerMA, reason, firstNonEmpty(notice.StaffText, notice.Text))
	return s.sendToStaff(ctx, destination, text, notice.Pages)
}

// alertMissingPages tells staff the owner got the text but not the receipt.
func (s *ownerNoticeSender) alertMissingPages(ctx context.Context, channel models.Channel, notice cloudifyorders.OwnerNotice, reason string) {
	destination, err := s.staffDestination(ctx, []models.Channel{channel})
	if err != nil {
		log.Printf("[owner-notice] event %s: %s; no staff recipient: %v", notice.EventID, reason, err)
		return
	}
	text := fmt.Sprintf("⚠️ Chủ nhóm đã nhận tin đơn %s (KH %s) nhưng chưa nhận được phiếu có mã QR.\nLý do: %s\nNhân viên gửi riêng giúp chủ nhóm phiếu dưới đây.", notice.OrderCode, notice.CustomerMA, reason)
	if err := s.sendToStaff(ctx, destination, text, notice.Pages); err != nil {
		log.Printf("[owner-notice] event %s: staff alert for missing pages failed: %v", notice.EventID, err)
	}
}

func ownerRouteReason(route string, err error) string {
	label := map[string]string{
		cloudifyorders.OwnerRouteOA:             "Zalo OA không nhắn 1:1 được",
		cloudifyorders.OwnerRoutePersonalZalo:   "Zalo cá nhân không nhắn 1:1 được",
		cloudifyorders.OwnerRouteInternbotDraft: "chưa gửi được bản nháp cho nhóm giám thị Internbot",
	}[route]
	if label == "" {
		label = route
	}
	message := err.Error()
	if r := []rune(message); len(r) > 160 {
		message = string(r[:160]) + "…"
	}
	return label + " (" + message + ")"
}

var _ cloudifyorders.OwnerNoticeSender = (*ownerNoticeSender)(nil)
