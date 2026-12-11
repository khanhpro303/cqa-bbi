package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestUnresolvedERPProductResultRequiresScopedEmptyLookup(t *testing.T) {
	for _, test := range []struct {
		resource string
		body     string
		want     bool
	}{
		{"inventory", "{\"status\":\"success\",\"lookup_outcome\":\"no_visible_match\",\"data\":[]}", true},
		{"inventory", "{\"status\":\"success\",\"data\":[{\"available\":0}]}", false},
		{"orders", "{\"status\":\"success\",\"lookup_outcome\":\"no_visible_match\",\"data\":[]}", false},
		{"inventory", "{\"status\":\"error\",\"lookup_outcome\":\"no_visible_match\"}", false},
		{"products", "{\"status\":\"success\",\"data\":[]}", false},
	} {
		if got := unresolvedERPProductResult(test.resource, []byte(test.body)); got != test.want {
			t.Fatalf("%s %s: got %t, want %t", test.resource, test.body, got, test.want)
		}
	}
}

func TestLegacyZaloProductLookupRecordsOnlyConfirmedMiss(t *testing.T) {
	installZaloHandoverNoteRedis(t)
	for _, tc := range []struct {
		name   string
		data   gin.H
		status int
		want   bool
	}{
		{"no match", gin.H{"status": "success", "data": []gin.H{}}, http.StatusOK, true},
		{"variants to choose", gin.H{"status": "success", "data": []gin.H{}, "available_sizes": []string{"XL"}}, http.StatusOK, false},
		{"lookup failed", gin.H{"status": "error"}, http.StatusBadGateway, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &engine.GroupPermissionContext{TenantID: "tenant", ChannelID: "channel", ZaloUserID: "customer", AgentType: "public",
				TurnID: "turn", UnansweredLookupID: tc.name, PersonalZalo: true}
			response := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(response)
			c.Writer = legacyZaloProductLookupWriter{ResponseWriter: c.Writer, ctx: t.Context(), resource: "products", permissions: p}
			c.JSON(tc.status, tc.data)
			if response.Code != tc.status || engine.HasZaloProductLookupMiss(t.Context(), p) != tc.want || engine.HasUnansweredLookup(t.Context(), p) {
				t.Fatalf("unexpected lookup evidence for HTTP %d %s", response.Code, response.Body)
			}
		})
	}
}
