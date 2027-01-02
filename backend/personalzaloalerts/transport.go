package personalzaloalerts

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// ErrUnconfirmed means the gateway may have sent the notice. Do not send a
// substitute notice with a different key or to another destination.
var ErrUnconfirmed = errors.New("chưa xác nhận được tin đã vào Zalo hay chưa, hãy xem trong Zalo trước khi gửi lại")

const (
	// noticeMessageIDHeader carries the id of the Zalo message a notice became.
	noticeMessageIDHeader = "X-Zalo-Message-Id"

	// MaxNoticeRunes is the longest text a personal Zalo account sends staff
	// in one message.
	MaxNoticeRunes      = 4000
	maxAccountsResponse = 4 << 20
)

var (
	zaloNoticeID     = regexp.MustCompile(`^[0-9]{1,64}$`)
	gatewayAccountID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	noticeHTTPClient = &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
)

type groupNotice struct {
	TenantID          string   `json:"tenantId"`
	ChannelID         string   `json:"channelId"`
	AccountExternalID string   `json:"accountExternalId"`
	GroupID           string   `json:"groupId,omitempty"`
	DeliveryID        string   `json:"deliveryId"`
	UserID            string   `json:"userId,omitempty"`
	Text              string   `json:"text,omitempty"`
	Filename          string   `json:"filename,omitempty"`
	ImageBase64       string   `json:"imageBase64,omitempty"`
	Caption           string   `json:"caption,omitempty"`
	StaffMemberIDs    []string `json:"staffMemberIds,omitempty"`

	BotChannels map[string]string `json:"botChannels,omitempty"`
}

// SendGroupNotice sends text to a group that the caller has checked is an
// internal recipient. The gateway checks the account's live membership and
// retains a receipt for this delivery key.
func SendGroupNotice(ctx context.Context, cfg *config.Config, channel models.Channel, groupID, deliveryKey, text string) error {
	_, err := SendTrackedGroupNotice(ctx, cfg, channel, groupID, deliveryKey, text)
	return err
}

// SendTrackedGroupNotice is SendGroupNotice that also returns the id of the
// Zalo message, or "" when the gateway did not give one.
func SendTrackedGroupNotice(ctx context.Context, cfg *config.Config, channel models.Channel, groupID, deliveryKey, text string) (string, error) {
	return sendStaffText(ctx, cfg, channel, groupID, true, deliveryKey, text, false)
}

// SendStaffText expects a validated internal group or an active whitelist entry.
func SendStaffText(ctx context.Context, cfg *config.Config, channel models.Channel, recipient string, isGroup bool, deliveryKey, text string) error {
	_, err := sendStaffText(ctx, cfg, channel, recipient, isGroup, deliveryKey, text, false)
	return err
}

// SendVerifiedGroupNotice requires a fresh roster of linked staff and verified tenant bots.
// It returns the id of the Zalo message, or "" when the gateway did not give
// one (an older gateway, or a delivery it had already completed).
func SendVerifiedGroupNotice(ctx context.Context, cfg *config.Config, channel models.Channel, groupID, deliveryKey, text string) (string, error) {
	return sendStaffText(ctx, cfg, channel, groupID, true, deliveryKey, text, true)
}

// SendGroupNoticeToMembers is SendVerifiedGroupNotice for one CRM group: only
// memberIDs, the account's owners and the tenant's bots may be in the live
// group, instead of anyone linked as staff on the channel.
func SendGroupNoticeToMembers(ctx context.Context, cfg *config.Config, channel models.Channel, groupID string, memberIDs []string, deliveryKey, text string) (string, error) {
	text = strings.TrimSpace(text)
	if len(memberIDs) == 0 || text == "" || strings.ContainsRune(text, '\x00') || utf8.RuneCountInString(text) > MaxNoticeRunes {
		return "", errors.New("invalid personal Zalo notice")
	}
	return sendStaffPart(ctx, cfg, channel, groupID, true, deliveryKey, "notice", groupNotice{Text: text, StaffMemberIDs: memberIDs}, true)
}

func sendStaffText(ctx context.Context, cfg *config.Config, channel models.Channel, recipient string, isGroup bool, deliveryKey, text string, verifyRoster bool) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" || strings.ContainsRune(text, '\x00') || utf8.RuneCountInString(text) > MaxNoticeRunes {
		return "", errors.New("invalid personal Zalo notice")
	}
	return sendStaffPart(ctx, cfg, channel, recipient, isGroup, deliveryKey, "notice", groupNotice{Text: text}, verifyRoster)
}

// SendStaffImage uses the same account and delivery checks for PNG reports and order pages.
func SendStaffImage(ctx context.Context, cfg *config.Config, channel models.Channel, recipient string, isGroup bool, deliveryKey, filename string, png []byte, caption string) error {
	return sendStaffImage(ctx, cfg, channel, recipient, isGroup, deliveryKey, filename, png, caption, false)
}

// SendVerifiedGroupImage applies the same fresh roster check as a text notice.
func SendVerifiedGroupImage(ctx context.Context, cfg *config.Config, channel models.Channel, groupID, deliveryKey, filename string, png []byte, caption string) error {
	return sendStaffImage(ctx, cfg, channel, groupID, true, deliveryKey, filename, png, caption, true)
}

func sendStaffImage(ctx context.Context, cfg *config.Config, channel models.Channel, recipient string, isGroup bool, deliveryKey, filename string, png []byte, caption string, verifyRoster bool) error {
	caption = strings.TrimSpace(caption)
	if len(png) == 0 || len(png) > 2<<20 || !strings.HasSuffix(filename, ".png") || caption == "" {
		return errors.New("invalid personal Zalo image")
	}
	_, err := sendStaffPart(ctx, cfg, channel, recipient, isGroup, deliveryKey, "receipt", groupNotice{Filename: filename, ImageBase64: base64.StdEncoding.EncodeToString(png), Caption: caption}, verifyRoster)
	return err
}

func sendStaffPart(ctx context.Context, cfg *config.Config, channel models.Channel, recipient string, isGroup bool, deliveryKey, kind string, part groupNotice, verifyRoster bool) (messageID string, sendErr error) {
	defer func() {
		if sendErr != nil {
			log.Printf("[personal-zalo] %s not sent: channel=%s recipient=%s: %s", kind, channel.ID, recipient, LogReason(sendErr))
		}
	}()
	if channel.ChannelType != "personal_zalo_import" || !channel.IsActive || channel.TenantID == "" || channel.ID == "" ||
		!zaloNoticeID.MatchString(channel.ExternalID) || !zaloNoticeID.MatchString(recipient) || recipient == channel.ExternalID || strings.TrimSpace(deliveryKey) == "" {
		return "", errors.New("invalid personal Zalo staff destination")
	}
	secret := strings.TrimSpace(os.Getenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET"))
	if cfg == nil || len(secret) < 32 {
		return "", errors.New("personal Zalo gateway is not configured")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.PersonalZaloGatewayBaseURL), "/")
	base, err := url.Parse(baseURL)
	if err != nil || base.Host == "" || (base.Scheme != "http" && base.Scheme != "https") ||
		base.User != nil || base.RawQuery != "" || base.ForceQuery || base.Fragment != "" {
		return "", errors.New("invalid personal Zalo gateway address")
	}

	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	route := "/orders/"
	if verifyRoster {
		if _, err := ValidateGroup(ctx, channel, recipient, nil); err != nil {
			return "", err
		}
		part.StaffMemberIDs, err = verifiedStaffMemberIDs(ctx, channel, part.StaffMemberIDs)
		if err != nil {
			return "", onChannel(channel, err)
		}
		part.BotChannels, err = GroupBotChannels(ctx, channel)
		if err != nil {
			return "", err
		}
		route = "/staff/"
	}
	accountID, err := findNoticeAccount(ctx, baseURL, secret, channel)
	if err != nil {
		return "", onChannel(channel, err)
	}

	// Retain the existing group text key to deduplicate retries across upgrades.
	scope := "cqa-personal-zalo-group-alert-v1"
	if isGroup {
		part.GroupID = recipient
	} else {
		part.UserID = recipient
		scope = "cqa-personal-zalo-staff-alert-v1"
	}
	if kind == "receipt" {
		scope += "-image"
	}
	key := strings.Join([]string{scope, channel.TenantID, channel.ID, channel.ExternalID, recipient, deliveryKey}, "\x00")
	id := sha256.Sum256([]byte(key))
	part.TenantID, part.ChannelID, part.AccountExternalID = channel.TenantID, channel.ID, channel.ExternalID
	part.DeliveryID = hex.EncodeToString(id[:])
	payload, err := json.Marshal(part)
	if err != nil {
		return "", err
	}
	chat := Chat{TenantID: channel.TenantID, ChannelID: channel.ID, AccountExternalID: channel.ExternalID, ThreadType: "user", ThreadID: recipient}
	if isGroup {
		chat.ThreadType = "group"
	}
	RememberSaid(ctx, chat, cmp.Or(part.Text, part.Caption))
	resp, err := requestNoticeGateway(ctx, http.MethodPost, baseURL+"/api/v1/accounts/"+url.PathEscape(accountID)+route+kind, secret, bytes.NewReader(payload))
	if err != nil {
		// A transport error can occur after the gateway has accepted the notice.
		return "", fmt.Errorf("%w: gateway request failed", ErrUnconfirmed)
	}
	defer resp.Body.Close()
	if err := noticeResponseError(resp); err != nil {
		return "", onChannel(channel, err)
	}
	if id := resp.Header.Get(noticeMessageIDHeader); zaloNoticeID.MatchString(id) {
		messageID = id
	}
	return messageID, nil
}

// UnverifiedMembersError is a staff notice held back because the live group
// has accounts that are neither verified staff nor one of the tenant's bots.
type UnverifiedMembersError struct {
	Total int
	Names []string // the first few, as the sending account sees them
}

func (e *UnverifiedMembersError) Error() string {
	return fmt.Sprintf("nhóm có %d tài khoản chưa xác minh là nhân viên%s nên thông báo nội bộ chưa được gửi. Liên kết các tài khoản này với nhân viên trong phần cài đặt kênh, hoặc đưa họ ra khỏi nhóm", e.Total, e.list())
}

func (e *UnverifiedMembersError) list() string {
	list := strings.Join(e.Names, ", ")
	if more := e.Total - len(e.Names); list != "" && more > 0 {
		list += fmt.Sprintf(" và %d tài khoản khác", more)
	}
	if list != "" {
		list = " (" + list + ")"
	}
	return list
}

// GatewayRefusal is a notice the gateway did not send, for a reason a person
// can act on. Code and Reason are the gateway's, for logs and support.
type GatewayRefusal struct {
	Status       int
	Code, Reason string
}

func (e *GatewayRefusal) Error() string {
	text := gatewayRefusals[e.Code]
	if reason := gatewayRosterReasons[e.Reason]; reason != "" && text == rosterUnreadable {
		text = reason
	}
	if text == "" {
		text = "cổng Zalo cá nhân từ chối gửi tin"
	}
	return text + " (" + e.ref() + ")"
}

func (e *GatewayRefusal) ref() string {
	ref := fmt.Sprintf("mã %d", e.Status)
	for _, part := range []string{e.Code, e.Reason} {
		if part != "" {
			ref += " " + part
		}
	}
	return ref
}

var gatewayRefusals = map[string]string{
	"account_not_connected":         errAccountDisconnected.Error(),
	"account_not_found":             errAccountDisconnected.Error(),
	"account_binding_mismatch":      errAccountDisconnected.Error(),
	"group_unavailable":             groupWithoutStaff,
	"supervisor_group_unavailable":  groupWithoutStaff,
	"group_roster_unavailable":      rosterUnreadable,
	"supervisor_roster_unavailable": rosterUnreadable,

	"order_notice_transport_unavailable": gatewayFailed,
	"order_draft_transport_unavailable":  gatewayFailed,
}

var gatewayRosterReasons = map[string]string{
	"hidden":     "nhóm đang ẩn danh sách thành viên nên chưa kiểm tra được ai đang ở trong nhóm. Nhờ trưởng nhóm cho phép xem thành viên rồi gửi lại",
	"incomplete": "Zalo trả về thiếu thành viên của nhóm nên chưa kiểm tra được ai đang ở trong nhóm. Thử lại sau ít phút",
}

const (
	groupWithoutStaff = "tài khoản Zalo này không còn trong nhóm, hoặc trong nhóm chưa có nhân viên nào đã liên kết"
	gatewayFailed     = "cổng Zalo cá nhân gặp lỗi nên tin chưa được gửi. Thử lại sau ít phút"
	rosterUnreadable  = "chưa đọc được danh sách thành viên nhóm từ Zalo. Thử lại sau ít phút"
)

var errAccountDisconnected = errors.New("tài khoản Zalo cá nhân này đang mất kết nối. Vào Kênh chat để kết nối lại rồi gửi lại")

// onChannel names the sending account in the errors a person has to act on:
// staff are linked per account, so the same group can pass on another one.
func onChannel(channel models.Channel, err error) error {
	var unverified *UnverifiedMembersError
	var refusal *GatewayRefusal
	if errors.Is(err, ErrNoLinkedStaff) || errors.Is(err, errAccountDisconnected) || errors.As(err, &unverified) || errors.As(err, &refusal) {
		return fmt.Errorf("Kênh %q: %w", channel.Name, err)
	}
	return err
}

// LogReason is err for a server log: the names of group members stay in the
// app, where the person who set up the notice needs them.
func LogReason(err error) string {
	var unverified *UnverifiedMembersError
	if errors.As(err, &unverified) {
		return fmt.Sprintf("group has %d unverified members", unverified.Total)
	}
	return err.Error()
}

// NoticeReason says to the person who asked for a group notice why it did not
// go out: the errors written for people as they are, the rest in general terms.
// Such a notice allows only the group's employees in CRM (SendGroupNoticeToMembers).
func NoticeReason(err error) string {
	var unverified *UnverifiedMembersError
	var refusal *GatewayRefusal
	switch {
	case errors.Is(err, ErrUnconfirmed):
		return ErrUnconfirmed.Error()
	case errors.Is(err, ErrGroupUnavailable):
		return "nhóm chưa được duyệt, hoặc chưa được xác nhận là chỉ có nhân viên trong phần cài đặt kênh"
	case errors.As(err, &unverified):
		return fmt.Sprintf("nhóm Zalo có %d tài khoản không nằm trong danh sách nhân viên của nhóm trong CRM%s. Thêm họ vào nhóm trong CRM nếu là nhân viên, hoặc đưa họ ra khỏi nhóm Zalo", unverified.Total, unverified.list())
	case errors.Is(err, ErrNoLinkedStaff), errors.Is(err, errAccountDisconnected), errors.As(err, &refusal):
		return err.Error()
	}
	return "hệ thống chưa gửi được tin lúc này"
}

func findNoticeAccount(ctx context.Context, baseURL, secret string, channel models.Channel) (string, error) {
	resp, err := requestNoticeGateway(ctx, http.MethodGet, baseURL+"/api/v1/accounts", secret, nil)
	if err != nil {
		return "", fmt.Errorf("look up personal Zalo gateway account: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("personal Zalo gateway account lookup returned HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAccountsResponse+1))
	if err != nil || len(raw) > maxAccountsResponse {
		return "", errors.New("unable to read personal Zalo gateway accounts")
	}
	var result struct {
		Accounts []struct {
			ID                string `json:"id"`
			TenantID          string `json:"tenantId"`
			ChannelID         string `json:"channelId"`
			AccountExternalID string `json:"accountExternalId"`
			ZaloUID           string `json:"zaloUid"`
			Status            string `json:"status"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", errors.New("invalid personal Zalo gateway account response")
	}
	id := ""
	for _, account := range result.Accounts {
		if account.Status != "connected" || account.TenantID != channel.TenantID || account.ChannelID != channel.ID ||
			account.AccountExternalID != channel.ExternalID || account.ZaloUID != channel.ExternalID || !gatewayAccountID.MatchString(account.ID) {
			continue
		}
		if id != "" {
			return "", errors.New("personal Zalo channel has ambiguous gateway accounts")
		}
		id = account.ID
	}
	if id == "" {
		return "", errAccountDisconnected
	}
	return id, nil
}

func requestNoticeGateway(ctx context.Context, method, endpoint, secret string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return noticeHTTPClient.Do(req)
}

func noticeResponseError(resp *http.Response) error {
	status := resp.StatusCode
	if status == http.StatusNoContent {
		return nil
	}
	var response struct {
		Error   string `json:"error"`
		Reason  string `json:"reason"`
		Total   int    `json:"total"`
		Members []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"members"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&response)
	refusal := &GatewayRefusal{Status: status, Code: response.Error, Reason: response.Reason}
	unconfirmed := fmt.Errorf("%w (%s)", ErrUnconfirmed, refusal.ref())
	switch {
	case status == http.StatusConflict && response.Error == "group_members_unverified":
		unverified := &UnverifiedMembersError{Total: max(response.Total, len(response.Members))}
		for _, member := range response.Members {
			name := strings.TrimSpace(member.Name)
			if name == "" {
				name = "ID " + member.ID
			}
			unverified.Names = append(unverified.Names, name)
		}
		return unverified
	case status == http.StatusConflict && response.Error == "delivery_id_conflict":
		return unconfirmed
	case status == http.StatusServiceUnavailable && gatewayRefusals[response.Error] != "":
		return refusal // The gateway answers these before it sends anything.
	case status == http.StatusUnprocessableEntity, status == http.StatusRequestTimeout,
		status >= http.StatusOK && status < http.StatusMultipleChoices, status >= http.StatusInternalServerError:
		return unconfirmed
	}
	return refusal
}
