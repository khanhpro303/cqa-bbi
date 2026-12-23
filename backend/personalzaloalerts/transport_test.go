package personalzaloalerts

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
)

const noticeAccount = `{"id":"bound-account","tenantId":"tenant","channelId":"channel","accountExternalId":"800","zaloUid":"800","status":"connected"}`

func noticeChannel() models.Channel {
	return models.Channel{
		ID: "channel", TenantID: "tenant", ExternalID: "800",
		ChannelType: "personal_zalo_import", IsActive: true,
	}
}

func TestSendGroupNoticeBindsAccountAndUsesStableDeliveryID(t *testing.T) {
	secret := strings.Repeat("t", 32)
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", secret)
	posts := make(chan groupNotice, 4)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+secret {
			t.Error("gateway request omitted the admin token")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/accounts":
			_, _ = w.Write([]byte(`{"accounts":[
				{"id":"other-tenant","tenantId":"other","channelId":"channel","accountExternalId":"800","zaloUid":"800","status":"connected"},
				{"id":"other-user","tenantId":"tenant","channelId":"channel","accountExternalId":"800","zaloUid":"802","status":"connected"},
				` + noticeAccount + `]}`))
		case "POST /api/v1/accounts/bound-account/orders/notice":
			if r.Header.Get("Content-Type") != "application/json" {
				t.Error("notice must use JSON")
			}
			var payload groupNotice
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Errorf("notice JSON: %v", err)
			}
			posts <- payload
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected gateway request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer gateway.Close()

	cfg := &config.Config{PersonalZaloGatewayBaseURL: gateway.URL}
	fetch := func(group, event, text string) groupNotice {
		t.Helper()
		if err := SendGroupNotice(t.Context(), cfg, noticeChannel(), group, event, text); err != nil {
			t.Fatal(err)
		}
		return <-posts
	}
	first := fetch("901", "case-event-1", " Bảo hành nhé ")
	retry := fetch("901", "case-event-1", "Bảo hành nhé\n20:00")
	otherEvent := fetch("901", "case-event-2", "Bảo hành nhé")
	otherGroup := fetch("902", "case-event-1", "Bảo hành nhé")
	if first.TenantID != "tenant" || first.ChannelID != "channel" || first.AccountExternalID != "800" ||
		first.GroupID != "901" || first.Text != "Bảo hành nhé" ||
		!regexp.MustCompile(`^[a-f0-9]{64}$`).MatchString(first.DeliveryID) {
		t.Fatalf("unexpected notice: %+v", first)
	}
	if first.DeliveryID != retry.DeliveryID || first.DeliveryID == otherEvent.DeliveryID || first.DeliveryID == otherGroup.DeliveryID {
		t.Fatal("delivery IDs must be stable per event and scoped to their group")
	}
}

func TestSendGroupNoticeRejectsMissingOrAmbiguousBinding(t *testing.T) {
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("t", 32))
	for _, tt := range []struct{ name, accounts string }{
		{"unrelated account", `{"id":"wrong","tenantId":"tenant","channelId":"channel","accountExternalId":"800","zaloUid":"801","status":"connected"}`},
		{"duplicate exact accounts", noticeAccount + "," + strings.Replace(noticeAccount, "bound-account", "second-account", 1)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Error("an unbound notice must not be sent")
				}
				_, _ = w.Write([]byte(`{"accounts":[` + tt.accounts + `]}`))
			}))
			defer gateway.Close()
			err := SendGroupNotice(t.Context(), &config.Config{PersonalZaloGatewayBaseURL: gateway.URL}, noticeChannel(), "901", "event", "Nhắc việc")
			if err == nil || errors.Is(err, ErrUnconfirmed) {
				t.Fatalf("want pre-send rejection, got %v", err)
			}
		})
	}
}

func TestSendGroupNoticeDistinguishesRejectionFromUnconfirmedDelivery(t *testing.T) {
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("t", 32))
	for _, tt := range []struct {
		name        string
		status      int
		body        string
		unconfirmed bool
	}{
		{"in progress", http.StatusAccepted, `{"status":"delivery_in_progress"}`, true},
		{"target missing", http.StatusConflict, `{"error":"group_unavailable"}`, false},
		{"conflicting receipt", http.StatusConflict, `{"error":"delivery_id_conflict"}`, true},
		{"unknown delivery", http.StatusUnprocessableEntity, `{"error":"order_notice_delivery_unknown"}`, true},
		{"roster unavailable", http.StatusServiceUnavailable, `{"error":"group_roster_unavailable"}`, false},
		{"proxy failure", http.StatusBadGateway, "", true},
		{"redirect", http.StatusTemporaryRedirect, "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /api/v1/accounts":
					_, _ = w.Write([]byte(`{"accounts":[` + noticeAccount + `]}`))
				case "POST /api/v1/accounts/bound-account/orders/notice":
					if tt.status == http.StatusTemporaryRedirect {
						w.Header().Set("Location", "/redirected")
					}
					w.WriteHeader(tt.status)
					_, _ = w.Write([]byte(tt.body))
				default:
					t.Errorf("unexpected gateway request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer gateway.Close()
			err := SendGroupNotice(t.Context(), &config.Config{PersonalZaloGatewayBaseURL: gateway.URL}, noticeChannel(), "901", "event", "Nhắc việc")
			if err == nil || errors.Is(err, ErrUnconfirmed) != tt.unconfirmed {
				t.Fatalf("error = %v, want unconfirmed = %v", err, tt.unconfirmed)
			}
		})
	}
}

func TestNoticeRefusalTellsAPersonWhatToDo(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		body   string
		want   []string
	}{
		{"hidden members", http.StatusServiceUnavailable, `{"error":"group_roster_unavailable","reason":"hidden"}`, []string{"ẩn danh sách thành viên", "mã 503 group_roster_unavailable hidden"}},
		{"incomplete members", http.StatusServiceUnavailable, `{"error":"group_roster_unavailable","reason":"incomplete"}`, []string{"thiếu thành viên"}},
		{"older gateway", http.StatusServiceUnavailable, `{"error":"supervisor_roster_unavailable"}`, []string{"chưa đọc được danh sách thành viên"}},
		{"disconnected", http.StatusServiceUnavailable, `{"error":"account_not_connected"}`, []string{"mất kết nối"}},
		{"no staff in the group", http.StatusConflict, `{"error":"group_unavailable"}`, []string{"không còn trong nhóm"}},
		{"unknown refusal", http.StatusBadRequest, `not json`, []string{"từ chối gửi tin (mã 400)"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			resp := &http.Response{StatusCode: tt.status, Body: io.NopCloser(strings.NewReader(tt.body))}
			err := onChannel(models.Channel{Name: "Bibiai"}, noticeResponseError(resp))
			var refusal *GatewayRefusal
			if !errors.As(err, &refusal) || errors.Is(err, ErrUnconfirmed) {
				t.Fatalf("want a definite refusal, got %v", err)
			}
			for _, want := range append(tt.want, `Kênh "Bibiai"`) {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("%q does not contain %q", err, want)
				}
			}
		})
	}
}

func TestNoticeLogOmitsMemberNames(t *testing.T) {
	got := LogReason(onChannel(models.Channel{Name: "Bibiai"}, &UnverifiedMembersError{Total: 2, Names: []string{"Anh Tư"}}))
	if strings.Contains(got, "Anh Tư") || !strings.Contains(got, "2 unverified") {
		t.Fatalf("log reason = %q", got)
	}
}
