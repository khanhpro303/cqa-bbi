package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

func TestListNotificationLogsFiltersCountAndPage(t *testing.T) {
	database := openDryRunHandlerDB(t)
	var queries []struct {
		sql  string
		vars []any
	}
	recordQuery := func(tx *gorm.DB) {
		queries = append(queries, struct {
			sql  string
			vars []any
		}{tx.Statement.SQL.String(), append([]any(nil), tx.Statement.Vars...)})
	}
	if err := database.Callback().Row().After("gorm:row").Register("test:notification-log-count-filter", recordQuery); err != nil {
		t.Fatal(err)
	}
	if err := database.Callback().Query().After("gorm:query").Register("test:notification-log-page-filter", func(tx *gorm.DB) {
		recordQuery(tx)
		if dest, ok := tx.Statement.Dest.(*[]models.NotificationLog); ok {
			*dest = []models.NotificationLog{{
				ID: "log-2", TenantID: "tenant-a", Source: "internal_work",
				ChannelType: "zalo_oa", Recipient: "group-1", Body: "failed",
				Status: "failed", SentAt: time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC),
			}}
		}
	}); err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	response := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(response)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/notification-logs?source=internal_work&status=failed&page=2&per_page=1", nil)
	ctx.Set("tenant_id", "tenant-a")
	ListNotificationLogs(ctx)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	var body struct {
		Data    []models.NotificationLog `json:"data"`
		Total   int64                    `json:"total"`
		Page    int                      `json:"page"`
		PerPage int                      `json:"per_page"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Page != 2 || body.PerPage != 1 || len(body.Data) != 1 || body.Data[0].ID != "log-2" {
		t.Fatalf("unexpected response: %+v", body)
	}
	if len(queries) != 2 {
		t.Fatalf("queries = %d, want count and page queries: %+v", len(queries), queries)
	}
	for i, query := range queries {
		if !strings.Contains(query.sql, "tenant_id = ?") || !strings.Contains(query.sql, "source = ?") || !strings.Contains(query.sql, "status = ?") {
			t.Fatalf("query %d missing filters: %s", i, query.sql)
		}
		if !slices.Contains(query.vars, any("tenant-a")) || !slices.Contains(query.vars, any("internal_work")) || !slices.Contains(query.vars, any("failed")) {
			t.Fatalf("query %d has wrong filter vars: %v", i, query.vars)
		}
	}
	if !strings.Contains(queries[1].sql, "ORDER BY sent_at DESC") || !strings.Contains(queries[1].sql, "LIMIT ? OFFSET ?") {
		t.Fatalf("page query is not ordered and paginated: %s", queries[1].sql)
	}
}

func TestListNotificationLogsRecognizesSupportedSourceAndStatusValues(t *testing.T) {
	for _, tc := range []struct {
		name, source, status   string
		wantSource, wantStatus bool
	}{
		{"debt alerts", "order_debt_hold", "unconfirmed", true, true},
		{"confirmed order", "order_confirm_debt", "sent", true, true},
		{"guard", "agent_memory_guard", "failed", true, true},
		{"successful internal work", "internal_work", "sent", true, true},
		{"unknown source", "unexpected", "failed", false, true},
		{"unknown status", "job", "queued", true, false},
		{"unknown values", "unexpected", "queued", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database := openDryRunHandlerDB(t)
			var pageQuery string
			var pageVars []any
			if err := database.Callback().Query().After("gorm:query").Register("test:notification-log-values", func(tx *gorm.DB) {
				if _, ok := tx.Statement.Dest.(*[]models.NotificationLog); ok {
					pageQuery = tx.Statement.SQL.String()
					pageVars = append([]any(nil), tx.Statement.Vars...)
				}
			}); err != nil {
				t.Fatal(err)
			}

			response := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(response)
			ctx.Request = httptest.NewRequest(http.MethodGet, "/notification-logs?source="+tc.source+"&status="+tc.status, nil)
			ctx.Set("tenant_id", "tenant-a")
			ListNotificationLogs(ctx)

			if response.Code != http.StatusOK || !strings.Contains(pageQuery, "tenant_id = ?") ||
				strings.Contains(pageQuery, "source = ?") != tc.wantSource || slices.Contains(pageVars, any(tc.source)) != tc.wantSource ||
				strings.Contains(pageQuery, "status = ?") != tc.wantStatus || slices.Contains(pageVars, any(tc.status)) != tc.wantStatus {
				t.Fatalf("filters not applied: status=%d sql=%s vars=%v", response.Code, pageQuery, pageVars)
			}
		})
	}
}

func TestListLogsReturnsErrorWhenDatabaseFails(t *testing.T) {
	for name, handler := range map[string]gin.HandlerFunc{"activity": ListActivityLogs, "notifications": ListNotificationLogs} {
		for _, stage := range []string{"count", "page"} {
			t.Run(name+"/"+stage, func(t *testing.T) {
				database := openDryRunHandlerDB(t)
				if err := database.Callback().Query().Before("gorm:query").Register("test:fail-log-query", func(tx *gorm.DB) {
					_, counting := tx.Statement.Dest.(*int64)
					if counting == (stage == "count") {
						tx.AddError(errors.New("private database failure"))
					}
				}); err != nil {
					t.Fatal(err)
				}
				response := httptest.NewRecorder()
				ctx, _ := gin.CreateTestContext(response)
				ctx.Request = httptest.NewRequest(http.MethodGet, "/logs", nil)
				ctx.Set("tenant_id", "tenant-a")
				handler(ctx)
				if response.Code != http.StatusInternalServerError || strings.Contains(response.Body.String(), "private database failure") {
					t.Fatalf("status %d body %s", response.Code, response.Body.String())
				}
			})
		}
	}
}
