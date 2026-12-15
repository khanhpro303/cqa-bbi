package customercases

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestComplaintWithoutRecipientStillSavedMySQL(t *testing.T) {
	connectTestMySQL(t)
	tenant, channel := setupTenant(t)
	stubModel(t, &fakeModel{})
	// A handover-only channel must never inherit that group for complaints.
	if err := db.DB.Model(&models.Channel{}).Where("id = ?", channel).
		Update("metadata", `{"complaint_cases":true,"handover_alert_group_id":"unrelated"}`).Error; err != nil {
		t.Fatal(err)
	}
	out, err := Record(t.Context(), Report{TenantID: tenant, ChannelID: channel, SubjectType: "user", SubjectID: "test-user",
		Source: SourceBot, TurnID: pkg.NewUUID(), Title: "Nội dung riêng tư"})
	if err != nil || out.Action != ActionCreated || out.StaffNotified || out.DeliveryStatus != "failed" {
		t.Fatalf("outcome = %+v, err = %v", out, err)
	}
	var saved models.CustomerCase
	if err := db.DB.Where("tenant_id = ? AND id = ?", tenant, out.Case.ID).First(&saved).Error; err != nil {
		t.Fatal(err)
	}
	rows, err := CaseAlerts(t.Context(), tenant, saved.ID)
	if err != nil || len(rows) != 1 || rows[0].GroupID != "" || rows[0].Error != "alert_group_not_configured" {
		t.Fatalf("unexpected delivery attempts: %+v, %v", rows, err)
	}
	checkComplaintErrors(t, saved, 1)
}

func checkComplaintErrors(t *testing.T, c models.CustomerCase, want int) {
	t.Helper()
	var logs []models.ActivityLog
	if err := db.DB.Where("tenant_id = ? AND action = ? AND resource_type = ? AND resource_id = ?",
		c.TenantID, "notification.complaint_error", "customer_case", c.ID).Find(&logs).Error; err != nil {
		t.Fatal(err)
	}
	if len(logs) != want {
		t.Fatalf("got %d system errors, want %d: %+v", len(logs), want, logs)
	}
	for _, row := range logs {
		if row.ErrorMessage == "" || !strings.Contains(row.Detail, c.DisplayRef()) || strings.Contains(row.Detail+row.ErrorMessage, c.Title) {
			t.Fatalf("system error must include the reference and no complaint content: %+v", row)
		}
	}
}

type complaintTransport func(*http.Request) (*http.Response, error)

func (f complaintTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// Exercise both entry surfaces with the same group bindings, receipts, and
// error policy. No request is allowed to reach an external service.
func TestComplaintRoutingParityMySQL(t *testing.T) {
	connectTestMySQL(t)
	key := strings.Repeat("e", 32)
	t.Setenv("ENCRYPTION_KEY", key)
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("DB_PASSWORD", "fixture")
	credentials, err := pkg.Encrypt([]byte(`{"access_token":"fixture"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	for _, surface := range []string{"zalo_oa", "personal_zalo_import"} {
		t.Run(surface, func(t *testing.T) {
			tenant, oaID := setupTenant(t)
			if err := db.DB.Model(&models.Channel{}).Where("id = ?", oaID).Updates(map[string]any{
				"is_active": true, "credentials_encrypted": credentials,
			}).Error; err != nil {
				t.Fatal(err)
			}
			primary := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oaID, ZaloGroupID: "201", Name: "stream"}
			backup := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oaID, ZaloGroupID: "202", Name: "backup"}
			if err := db.DB.Create(&[]models.CRMGroup{primary, backup}).Error; err != nil {
				t.Fatal(err)
			}
			ch := models.Channel{ID: oaID, TenantID: tenant, ChannelType: surface, CredentialsEncrypted: credentials, IsActive: true}
			if surface == "personal_zalo_import" {
				ch.ID = pkg.NewUUID()
				ch.Metadata = "{}"
				ch.ExternalID = "800"
				if err := db.DB.Create(&ch).Error; err != nil {
					t.Fatal(err)
				}
			}
			for _, tc := range []struct {
				name, stream, fallback, successAt, want string
				ambiguous                               bool
			}{
				{"primary success", primary.ID, backup.ID, "201", "201", false},
				{"no stream", "", backup.ID, "202", "202", false},
				{"missing stream group", pkg.NewUUID(), backup.ID, "202", "202", false},
				{"primary rejected", primary.ID, backup.ID, "202", "201,202", false},
				{"both rejected", primary.ID, backup.ID, "", "201,202", false},
				{"no fallback", primary.ID, "", "", "201", false},
				{"no route", "", "", "", "", false},
				{"identical groups", primary.ID, primary.ID, "", "201", false},
				{"missing receipt", primary.ID, backup.ID, "", "201", true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					var calls []string
					http.DefaultTransport = complaintTransport(func(r *http.Request) (*http.Response, error) {
						var msg struct {
							Recipient struct {
								Group string `json:"group_id"`
							} `json:"recipient"`
						}
						if r.URL.Hostname() != "openapi.zalo.me" || json.NewDecoder(r.Body).Decode(&msg) != nil {
							return nil, fmt.Errorf("unexpected request")
						}
						got := msg.Recipient.Group
						calls = append(calls, got)
						body := `{"error":-1}`
						if tc.ambiguous {
							body = `{"error":0}`
						} else if got == tc.successAt {
							body = fmt.Sprintf(`{"error":0,"data":{"message_id":"ack","group_id":%q}}`, got)
						}
						return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
					})
					ch.Metadata = fmt.Sprintf(`{"complaint_cases":true,"complaint_fallback_group_id":%q,"handover_alert_group_id":%q}`, tc.fallback, backup.ID)
					c := models.CustomerCase{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: ch.ID, SubjectType: "user", SubjectID: "test",
						CaseKind: CaseKindComplaint, Type: "complaint", Severity: "medium", Title: "Nội dung riêng tư", Images: "[]", Status: StatusOpen, Source: SourceBot}
					if err := db.DB.Create(&c).Error; err != nil {
						t.Fatal(err)
					}
					a := engine.CaseAlert{TenantID: tenant, CaseID: c.ID, Channel: ch, Kind: ActionCreated, GroupID: tc.stream, Title: c.Title}
					sent := sendAlert(t.Context(), ch, a)
					if sent != (tc.successAt != "") || strings.Join(calls, ",") != tc.want {
						t.Fatalf("sent=%t calls=%v want=%s", sent, calls, tc.want)
					}
					wantLogs := 1
					if sent {
						wantLogs = 0
					}
					checkComplaintErrors(t, c, wantLogs)
				})
			}
		})
	}
}

func TestComplaintTurnLookupFailureIsNotAnEmptyTurnMySQL(t *testing.T) {
	connectTestMySQL(t)
	tenant, _ := setupTenant(t)
	turnID := pkg.NewUUID()
	if state, err := LookupComplaintTurn(t.Context(), tenant, turnID); err != nil || state.Recorded || state.Notified {
		t.Fatalf("empty turn = %+v, %v", state, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := LookupComplaintTurn(ctx, tenant, turnID); !errors.Is(err, context.Canceled) {
		t.Fatalf("failed status query must block handover, got %v", err)
	}
}
