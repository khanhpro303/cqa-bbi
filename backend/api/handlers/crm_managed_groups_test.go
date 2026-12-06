package handlers

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

type dryRunTxConnector struct{}

func (dryRunTxConnector) Connect(context.Context) (driver.Conn, error) { return dryRunTxConn{}, nil }
func (dryRunTxConnector) Driver() driver.Driver                        { return nil }

type dryRunTxConn struct{}

func (dryRunTxConn) Prepare(string) (driver.Stmt, error) { return dryRunTxStmt{}, nil }
func (dryRunTxConn) Close() error                        { return nil }
func (dryRunTxConn) Begin() (driver.Tx, error)           { return dryRunTx{}, nil }

type dryRunTxStmt struct{}

func (dryRunTxStmt) Close() error                               { return nil }
func (dryRunTxStmt) NumInput() int                              { return -1 }
func (dryRunTxStmt) Exec([]driver.Value) (driver.Result, error) { return driver.RowsAffected(0), nil }
func (dryRunTxStmt) Query([]driver.Value) (driver.Rows, error)  { return nil, nil }

type dryRunTx struct{}

func (dryRunTx) Commit() error   { return nil }
func (dryRunTx) Rollback() error { return nil }

func TestSetCRMGroupManagementValidationAndUnassignSQL(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const groupID = "230e0c1a-95ed-45be-bb89-d97067bab1c9"
	const secondGroupID = "a6310e2f-9784-4227-b058-8c09bf0042aa"

	sqlConn := sql.OpenDB(dryRunTxConnector{})
	t.Cleanup(func() { _ = sqlConn.Close() })

	database, err := gorm.Open(mysql.New(mysql.Config{
		Conn: sqlConn, SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}

	var matchedIDs []string
	var updateSQL string
	var updateVars []any
	if err := database.Callback().Query().After("gorm:query").Register("test:crm-managed-groups-query", func(tx *gorm.DB) {
		if tx.Statement.Table == "crm_groups" {
			if dest, ok := tx.Statement.Dest.(*[]string); ok {
				*dest = append([]string(nil), matchedIDs...)
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := database.Callback().Update().After("gorm:update").Register("test:crm-managed-groups-update", func(tx *gorm.DB) {
		if tx.Statement.Table == "crm_groups" {
			updateSQL = tx.Statement.SQL.String()
			updateVars = append([]any(nil), tx.Statement.Vars...)
		}
	}); err != nil {
		t.Fatal(err)
	}

	previousDB := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = previousDB })

	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("tenant_id", "tenant-1") })
	router.POST("/management", SetCRMGroupManagement(&config.Config{}))

	post := func(body string, wantStatus int) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/management", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != wantStatus {
			t.Fatalf("POST %s -> %d want %d: %s", body, rec.Code, wantStatus, rec.Body.String())
		}
		return rec.Body.String()
	}

	// Reject missing needs_management, empty IDs, or non-canonical UUIDs.
	post(`{"group_ids":["`+groupID+`"]}`, http.StatusBadRequest)
	post(`{"group_ids":[],"needs_management":false}`, http.StatusBadRequest)
	post(`{"group_ids":["not-a-uuid"],"needs_management":false}`, http.StatusBadRequest)

	// Missing/archived/foreign group returns 404 without running UPDATE.
	matchedIDs = nil
	updateSQL = ""
	if got := post(`{"group_ids":["`+groupID+`"],"needs_management":false}`, http.StatusNotFound); !strings.Contains(got, "crm_group_not_found") {
		t.Fatalf("expected crm_group_not_found, got %s", got)
	}
	if updateSQL != "" {
		t.Fatalf("unexpected UPDATE on missing group: %s", updateSQL)
	}

	// Valid unassign explicitly updates needs_management=false for deduplicated active tenant groups.
	matchedIDs = []string{groupID, secondGroupID}
	updateSQL = ""
	updateVars = nil
	body := `{"group_ids":["` + secondGroupID + `","` + groupID + `","` + groupID + `"],"needs_management":false}`
	got := post(body, http.StatusOK)
	if !strings.Contains(got, `"updated":2`) || !strings.Contains(got, `"pending_roster":0`) {
		t.Fatalf("unexpected unassign response: %s", got)
	}
	if !strings.Contains(updateSQL, "`needs_management`=?") || !strings.Contains(updateSQL, "`archived_at` IS NULL") {
		t.Fatalf("unexpected update SQL: %s", updateSQL)
	}
	if len(updateVars) == 0 || updateVars[0] != false {
		t.Fatalf("first update var must be false, got %#v (sql=%s)", updateVars, updateSQL)
	}
}
