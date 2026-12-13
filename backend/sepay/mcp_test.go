package sepay

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type fixtureTransport func(*http.Request) (*http.Response, error)

func (f fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fixtureResponse(status int, contentType, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{contentType}}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestCallMCPNegotiatesAndReadsTransaction(t *testing.T) {
	var calls int
	const endpoint = "https://fixture.example/mcp"
	client := &http.Client{Transport: fixtureTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != endpoint || r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer fixture" ||
			r.Header.Get("Accept") != "application/json, text/event-stream" {
			t.Fatalf("incorrect MCP request for step %d", calls)
		}
		var body struct {
			ID     *int   `json:"id"`
			Method string `json:"method"`
			Params struct {
				Name            string            `json:"name"`
				ProtocolVersion string            `json:"protocolVersion"`
				Arguments       map[string]string `json:"arguments"`
			} `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if calls > 1 && (r.Header.Get("MCP-Session-Id") != "session" || r.Header.Get("MCP-Protocol-Version") != "2025-03-26") {
			t.Fatalf("MCP session headers missing on step %d", calls)
		}
		switch calls {
		case 1:
			if body.Method != "initialize" || body.ID == nil || *body.ID != 1 || body.Params.ProtocolVersion != mcpProtocol {
				t.Fatalf("initialize = %+v", body)
			}
			resp := fixtureResponse(200, "application/json", `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-03-26"}}`)
			resp.Header.Set("MCP-Session-Id", "session")
			return resp, nil
		case 2:
			if body.ID != nil || body.Method != "notifications/initialized" {
				t.Fatalf("initialized = %+v", body)
			}
			return fixtureResponse(202, "", ""), nil
		default:
			if body.Method != "tools/call" || body.Params.Name != "list_transactions" || body.Params.Arguments["payment_code"] != "DH001" {
				t.Fatalf("tool call = %+v", body)
			}
			return fixtureResponse(200, "text/event-stream; charset=utf-8", "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\"}\n\n"+
				"data: {\"jsonrpc\":\"2.0\",\"id\":2,\n"+
				"data: \"result\":{\"structuredContent\":{\"amount\":9007199254740993,\"next_cursor\":\"p2\"}}}\n\n"), nil
		}
	})}
	result, err := callMCP(t.Context(), client, endpoint, "fixture", "list_transactions", json.RawMessage(`{"payment_code":"DH001"}`))
	if err != nil || calls != 3 || result.IsError || result.Text != `{"amount":9007199254740993,"next_cursor":"p2"}` {
		t.Fatalf("call = %+v, %v (%d requests)", result, err, calls)
	}
}

func TestMCPFailureDoesNotReturnUpstreamBody(t *testing.T) {
	client := &http.Client{Transport: fixtureTransport(func(*http.Request) (*http.Response, error) {
		return fixtureResponse(401, "application/json", `{"debug":"sensitive upstream details"}`), nil
	})}
	_, err := callMCP(t.Context(), client, "https://fixture.example/mcp", "fixture", "list_transactions", json.RawMessage(`{}`))
	var status mcpHTTPStatus
	if !errors.As(err, &status) || status != http.StatusUnauthorized || strings.Contains(err.Error(), "sensitive") {
		t.Fatalf("call error = %v", err)
	}
}

func TestSePayWriteToolRejectedBeforeTokenLookup(t *testing.T) {
	result, err := (Client{}).Call(t.Context(), "tenant", "sepay_replay_webhook", json.RawMessage(`{}`))
	if err != nil || !result.IsError {
		t.Fatalf("write tool result = %+v, %v", result, err)
	}
}
