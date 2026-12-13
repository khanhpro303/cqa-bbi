package sepay

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	mcpProtocol       = "2025-06-18"
	maxMCPBody        = 512 << 10
	maxMCPResultRunes = 38_000
)

var (
	errMCPProtocol = errors.New("invalid SePay MCP response")
	mcpHTTPClient  = &http.Client{
		Timeout: 8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
)

type TokenSource interface {
	Status(ctx context.Context, tenantID string) (Status, error)
	AccessToken(ctx context.Context, tenantID string) (string, error)
}

type Client struct {
	Tokens TokenSource
}

type Result struct {
	Text    string
	IsError bool
}

func (c Client) Call(ctx context.Context, tenantID, name string, args json.RawMessage) (Result, error) {
	remoteName, ok := mcpToolName(name)
	if !ok {
		return Result{Text: "Công cụ SePay này không được cấp quyền trong CQA.", IsError: true}, nil
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(args, &object) != nil || object == nil {
		return Result{Text: "Tham số tra cứu SePay phải là một đối tượng JSON.", IsError: true}, nil
	}
	token, err := c.Tokens.AccessToken(ctx, tenantID)
	if errors.Is(err, ErrReconnect) {
		return Result{Text: "Quản trị viên cần kết nối lại SePay trong CQA.", IsError: true}, nil
	}
	if err != nil {
		return Result{}, err
	}
	result, err := callMCP(ctx, mcpHTTPClient, sepayMCPEndpoint, token, remoteName, args)
	if err == nil {
		return result, nil
	}
	var status mcpHTTPStatus
	var rpc mcpRPCError
	switch {
	case errors.As(err, &status) && status == http.StatusUnauthorized:
		return Result{Text: "Phiên SePay đã hết hạn hoặc bị thu hồi. Quản trị viên cần kết nối lại SePay trong CQA.", IsError: true}, nil
	case errors.As(err, &status) && status == http.StatusForbidden:
		return Result{Text: "Kết nối SePay chưa có quyền đọc dữ liệu được hỏi.", IsError: true}, nil
	case errors.As(err, &status) && status == http.StatusTooManyRequests:
		return Result{Text: "SePay đang giới hạn lượt tra cứu. Vui lòng thử lại sau.", IsError: true}, nil
	case errors.As(err, &rpc) && rpc == -32602:
		return Result{Text: "SePay từ chối tham số tra cứu. Hãy kiểm tra bộ lọc.", IsError: true}, nil
	default:
		return Result{}, err
	}
}

// GetConnectionInfo validates the newly authorized MCP connection. Only the
// company label is retained by CQA, even if SePay returns other identity data.
func GetConnectionInfo(ctx context.Context, accessToken string) (string, error) {
	result, err := callMCP(ctx, mcpHTTPClient, sepayMCPEndpoint, accessToken, "get_connection_info", json.RawMessage(`{}`))
	if err != nil {
		return "", err
	}
	if result.IsError || result.Text == "" {
		return "", errMCPProtocol
	}
	var data struct {
		Company     json.RawMessage `json:"company"`
		CompanyName string          `json:"company_name"`
		Connection  *struct {
			Company     json.RawMessage `json:"company"`
			CompanyName string          `json:"company_name"`
		} `json:"connection"`
	}
	if json.Unmarshal([]byte(result.Text), &data) != nil {
		return "", nil
	}
	if data.Connection != nil && data.CompanyName == "" && len(data.Company) == 0 {
		data.Company, data.CompanyName = data.Connection.Company, data.Connection.CompanyName
	}
	name := data.CompanyName
	if name == "" && json.Unmarshal(data.Company, &name) != nil {
		var company struct{ Name string }
		_ = json.Unmarshal(data.Company, &company)
		name = company.Name
	}
	return strings.TrimSpace(name), nil
}

func callMCP(ctx context.Context, httpClient *http.Client, endpoint, token, name string, args json.RawMessage) (Result, error) {
	if token == "" {
		return Result{}, ErrReconnect
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	session := mcpSession{client: httpClient, endpoint: endpoint, token: token}
	init, err := session.post(ctx, 1, "initialize", map[string]any{
		"protocolVersion": mcpProtocol,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]string{"name": "CQA", "version": "1.0"},
	})
	if err != nil {
		return Result{}, err
	}
	var negotiated struct {
		Version string `json:"protocolVersion"`
	}
	if json.Unmarshal(init, &negotiated) != nil || (negotiated.Version != mcpProtocol && negotiated.Version != "2025-03-26" && negotiated.Version != "2025-11-25") {
		return Result{}, errMCPProtocol
	}
	session.version = negotiated.Version
	if _, err := session.post(ctx, 0, "notifications/initialized", nil); err != nil {
		return Result{}, err
	}
	raw, err := session.post(ctx, 2, "tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return Result{}, err
	}
	var data struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Structured json.RawMessage `json:"structuredContent"`
		IsError    bool            `json:"isError"`
	}
	if json.Unmarshal(raw, &data) != nil {
		return Result{}, errMCPProtocol
	}
	var result string
	if len(data.Structured) > 0 && string(data.Structured) != "null" {
		result = string(data.Structured)
	} else {
		parts := make([]string, 0, len(data.Content))
		for _, block := range data.Content {
			if block.Type == "text" && block.Text != "" {
				parts = append(parts, block.Text)
			}
		}
		result = strings.Join(parts, "\n")
	}
	if strings.TrimSpace(result) == "" {
		return Result{}, errMCPProtocol
	}
	if utf8.RuneCountInString(result) > maxMCPResultRunes {
		return Result{Text: "Kết quả SePay quá dài. Hãy thử khoảng ngày ngắn hơn hoặc giảm số bản ghi mỗi trang.", IsError: true}, nil
	}
	return Result{Text: result, IsError: data.IsError}, nil
}

type mcpSession struct {
	client   *http.Client
	endpoint string
	token    string
	version  string
	id       string
}

type mcpHTTPStatus int

func (e mcpHTTPStatus) Error() string { return fmt.Sprintf("SePay MCP HTTP %d", e) }

type mcpRPCError int

func (e mcpRPCError) Error() string { return fmt.Sprintf("SePay MCP RPC error %d", e) }

type mcpReply struct {
	Version string              `json:"jsonrpc"`
	ID      json.RawMessage     `json:"id"`
	Result  json.RawMessage     `json:"result"`
	Error   *struct{ Code int } `json:"error"`
}

func (s *mcpSession) post(ctx context.Context, id int, method string, params any) (json.RawMessage, error) {
	message, err := json.Marshal(struct {
		Version string `json:"jsonrpc"`
		ID      int    `json:"id,omitempty"`
		Method  string `json:"method"`
		Params  any    `json:"params,omitempty"`
	}{"2.0", id, method, params})
	if err != nil {
		return nil, errMCPProtocol
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(message))
	if err != nil {
		return nil, errMCPProtocol
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+s.token)
	if s.id != "" {
		req.Header.Set("MCP-Session-Id", s.id)
	}
	if s.version != "" {
		req.Header.Set("MCP-Protocol-Version", s.version)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("cannot reach SePay MCP")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, mcpHTTPStatus(resp.StatusCode)
	}
	if id == 0 {
		return nil, nil
	}
	if method == "initialize" {
		s.id = resp.Header.Get("MCP-Session-Id")
	}
	contentType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	body := io.LimitReader(resp.Body, maxMCPBody+1)
	var reply mcpReply
	switch contentType {
	case "application/json":
		raw, err := io.ReadAll(body)
		if err != nil || len(raw) > maxMCPBody || json.Unmarshal(raw, &reply) != nil {
			return nil, errMCPProtocol
		}
	case "text/event-stream":
		reply = streamReply(body, id)
	default:
		return nil, errMCPProtocol
	}
	if reply.Version != "2.0" || string(reply.ID) != strconv.Itoa(id) {
		return nil, errMCPProtocol
	}
	if reply.Error != nil {
		return nil, mcpRPCError(reply.Error.Code)
	}
	if len(reply.Result) == 0 || string(reply.Result) == "null" {
		return nil, errMCPProtocol
	}
	return reply.Result, nil
}

func streamReply(body io.Reader, id int) mcpReply {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 4096), maxMCPBody)
	var event bytes.Buffer
	wantID := strconv.Itoa(id)
	for scanner.Scan() {
		line := scanner.Bytes()
		if data, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			data, _ = bytes.CutPrefix(data, []byte(" "))
			event.Write(data)
			event.WriteByte('\n')
			continue
		}
		if len(line) == 0 && event.Len() > 0 {
			var reply mcpReply
			if json.Unmarshal(event.Bytes(), &reply) == nil && string(reply.ID) == wantID {
				return reply
			}
			event.Reset()
		}
	}
	return mcpReply{}
}
