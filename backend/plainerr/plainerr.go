// Package plainerr turns a technical error into words for the staff who read
// the app's notices on Zalo, Telegram and email: what happened, what to do,
// and a short code for whoever looks into it. The full error stays in the
// server log and on the app's own pages.
package plainerr

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Kind is why a call to another system failed, as far as its error tells.
type Kind int

const (
	Unknown Kind = iota
	Refused      // key or permission not accepted
	Quota        // plan or credit used up
	Busy         // too many calls at once
	Model        // the model picked does not exist there
	NoKey        // no API key saved in the app
	Timeout
	Down // the other system reports its own failure
	Network
)

// NeedsPerson reports whether k stays until someone changes a setting.
func (k Kind) NeedsPerson() bool {
	return k == Refused || k == Quota || k == Model || k == NoKey
}

// kindKeys are the names of the kinds in the database and the API.
var kindKeys = map[Kind]string{
	Refused: "refused", Quota: "quota", Busy: "busy", Model: "model", NoKey: "no_key",
	Timeout: "timeout", Down: "down", Network: "network",
}

// Key is k's name in the database and the API, "" when k is Unknown.
func (k Kind) Key() string { return kindKeys[k] }

// KindOf is the kind Key names, or Unknown.
func KindOf(key string) Kind {
	for kind, name := range kindKeys {
		if name == key {
			return kind
		}
	}
	return Unknown
}

var statusPattern = regexp.MustCompile(`(?i)\b(?:error|status|returned|http)(?: code)?[ :]+([45]\d\d)\b|": ([45]\d\d) [A-Z]`)

// Status is the HTTP status text names, or 0.
func Status(text string) int {
	match := statusPattern.FindStringSubmatch(text)
	if match == nil {
		return 0
	}
	status, _ := strconv.Atoi(match[1] + match[2])
	return status
}

func hasAny(text string, hints ...string) bool {
	for _, hint := range hints {
		if strings.Contains(text, hint) {
			return true
		}
	}
	return false
}

// Classify reads the error text; status is its HTTP status when the caller
// knows it, else 0.
func Classify(text string, status int) Kind {
	if status == 0 {
		status = Status(text)
	}
	text = strings.ToLower(text)
	quota := hasAny(text, "exceeded your current quota", "billing", "credit balance", "insufficient credit")
	switch {
	case status == 402, hasAny(text, "insufficient_quota", "billing_not_active", "billing_hard_limit"),
		(status == 429 || quota) && hasAny(text, "perday", "per-day"):
		return Quota
	case (status == 429 || quota) && hasAny(text, "rate_limit_exceeded", "perminute", "please retry in", "try again in"):
		// Gemini writes "exceeded your current quota" and OpenAI links its
		// billing page for a limit that passes within a minute too. Langflow
		// wraps either in a status of its own.
		return Busy
	case quota:
		return Quota
	case status == 429, hasAny(text, "rate limit", "rate_limit", "resource_exhausted", "too many requests"):
		return Busy
	case hasAny(text, "model not found", "model_not_found", "unknown model", "no such model"),
		strings.Contains(text, "model") && (status == 404 || strings.Contains(text, "does not exist")):
		return Model
	case status == 0 && hasAny(text, "api key not configured", "missing api key", "no api key"):
		return NoKey
	case status == 401, status == 403,
		hasAny(text, "unauthorized", "forbidden", "invalid api key", "invalid_api_key", "incorrect api key", "api key not valid"):
		return Refused
	case status == 408, status == 504, hasAny(text, "deadline exceeded", "timeout", "timed out"):
		return Timeout
	case status >= 500:
		return Down
	case hasAny(text, "connection refused", "connection reset", "no such host", "unexpected eof", "dial tcp", "broken pipe"):
		return Network
	}
	return Unknown
}

// Cause says what happened to the call to service, as a clause without a
// full stop.
func (k Kind) Cause(service string) string {
	switch k {
	case Refused:
		return service + " từ chối kết nối, có thể do khóa API hoặc quyền truy cập"
	case Quota:
		return service + " đã hết hạn mức sử dụng"
	case Busy:
		return service + " đang nhận quá nhiều yêu cầu cùng lúc"
	case Model:
		return service + " không có model đang chọn"
	case NoKey:
		return "chưa có khóa API của " + service
	case Timeout:
		return service + " phản hồi quá chậm"
	case Down:
		return service + " đang gặp sự cố"
	case Network:
		return "không kết nối được tới " + service
	}
	return service + " báo lỗi chưa rõ nguyên nhân"
}

// Fix is what an administrator does about k at service, as a clause after
// "Nhờ quản trị viên"; "" when nobody has to change a setting.
func (k Kind) Fix(service string) string {
	switch k {
	case Refused:
		return "kiểm tra khóa API và quyền truy cập của " + service
	case Quota:
		return "kiểm tra gói cước và hạn mức của " + service
	case Model:
		return "chọn lại model của " + service
	case NoKey:
		return "lưu khóa API của " + service
	}
	return ""
}

// ServiceName is an AI provider's name as staff know it.
func ServiceName(provider string) string {
	switch provider = strings.TrimSpace(provider); provider {
	case "":
		return "dịch vụ AI"
	case "9router":
		return "9Router"
	case "openai":
		return "OpenAI"
	case "openrouter":
		return "OpenRouter"
	}
	return Sentence(provider)
}

// services are the systems an error text may name, the most telling first.
// "openai" alone is not telling: the client of every OpenAI-compatible
// provider (9Router, OpenRouter) writes it.
var services = []struct{ hint, name string }{
	{"9router", "9Router"},
	{"openrouter", "OpenRouter"},
	{"langflow", "Langflow"},
	{"gemini", "Gemini"},
	{"claude", "Claude"},
	{"openai", "dịch vụ AI"},
	{"ai config", "dịch vụ AI"},
	{"cloudify", "Cloudify"},
	{"erp", "ERP"},
	{"telegram", "Telegram"},
	{"zalo", "Zalo"},
}

func serviceIn(text string) string {
	text = strings.ToLower(text)
	for _, service := range services {
		at := strings.Index(text, service.hint)
		if at >= 0 && (at == 0 || !unicode.IsLetter(rune(text[at-1]))) {
			return service.name
		}
	}
	return "dịch vụ liên quan"
}

// Diagnosis is what an error tells staff.
type Diagnosis struct {
	Causes []string // clauses without a full stop
	Fixes  []string // Kind.Fix clauses; empty when nobody has to act
	Codes  []string // short references for support
	Known  bool     // every cause was recognised
}

// part is one provider's error in a text.
type part struct{ provider, model, text string }

var partPattern = regexp.MustCompile(`(?:^|\s)(claude|gemini|openai|openrouter|9router)/(\S+): `)

// parts splits the error of a call with backup models into one part per
// provider: ai.NewFallbackProvider writes each as "provider/model: error".
func parts(text string) []part {
	marks := partPattern.FindAllStringSubmatchIndex(text, -1)
	out := make([]part, 0, len(marks))
	for i, m := range marks {
		end := len(text)
		if i+1 < len(marks) {
			end = marks[i+1][0]
		}
		out = append(out, part{text[m[2]:m[3]], text[m[4]:m[5]], text[m[1]:end]})
	}
	return out
}

// toolServer marks an error of the app's own tool server, not the AI provider.
const toolServer = "mcp tools/"

// Lasting reports whether the error text of a call stays until someone
// changes a setting, so that calling again is useless. A call with backup
// models is lasting when every one of its models is. status is as in Diagnose.
func Lasting(text string, status int) bool {
	chain := parts(text)
	if len(chain) > 0 {
		status = 0
	} else {
		chain = []part{{text: text}}
	}
	for _, p := range chain {
		if strings.Contains(p.text, toolServer) || !Classify(p.text, status).NeedsPerson() {
			return false
		}
	}
	return true
}

// SeveralModels reports whether text holds the errors of a model and its
// backups, each of which may have failed for its own reason.
func SeveralModels(text string) bool { return len(parts(text)) > 1 }

const codeLimit = 120

// Diagnose explains the error text of a call. provider and model, which may
// be empty, are what the caller asked for, and status the HTTP status it knows;
// a text naming its own providers wins over them.
func Diagnose(text, provider, model string, status int) Diagnosis {
	out := Diagnosis{Known: true}
	add := func(list *[]string, item string) {
		if item != "" && !slices.Contains(*list, item) {
			*list = append(*list, item)
		}
	}
	chain := parts(text)
	if len(chain) > 0 {
		status = 0
	} else {
		chain = []part{{provider, model, text}}
	}
	for i, p := range chain {
		service := serviceIn(p.text)
		if p.provider != "" {
			service = ServiceName(p.provider)
		}
		at := status
		if at == 0 {
			at = Status(p.text)
		}
		kind := Classify(p.text, at)
		switch {
		case strings.Contains(p.text, toolServer):
			service = "máy chủ công cụ của app"
			if kind.NeedsPerson() {
				kind = Down
			}
		case service == "Langflow" && at >= 500 && kind.NeedsPerson():
			// Langflow answered; a model inside the flow was refused.
			service = "model trong flow Langflow"
		}
		label := service
		if i > 0 {
			label += " (dự phòng)"
		}
		add(&out.Causes, kind.Cause(label))
		add(&out.Fixes, kind.Fix(service))
		out.Known = out.Known && kind != Unknown
		code := Code(p.text, at)
		if code == "" {
			code = Clean(p.text, codeLimit)
		}
		if name := strings.Trim(strings.TrimSpace(p.provider)+" / "+strings.TrimSpace(p.model), " /"); name != "" {
			code = name + ": " + code
		}
		add(&out.Codes, code)
	}
	return out
}

var secretPattern = regexp.MustCompile(`(?i)(bearer\s+[A-Za-z0-9._~+/=-]{8,}|\b(?:sk|pk|rk|xai|gsk|AIza)[-_A-Za-z0-9]{12,}|(?:api[_-]?key|token|key|password)=[^\s&"]+)`)

// Clean is text on one line, secrets hidden, at most limit characters.
func Clean(text string, limit int) string {
	text = strings.Join(strings.Fields(secretPattern.ReplaceAllString(text, "[đã ẩn]")), " ")
	if r := []rune(text); len(r) > limit {
		text = string(r[:limit]) + "…"
	}
	return text
}

var slugPattern = regexp.MustCompile(`^[a-z][a-z0-9]*(?:_[a-z0-9]+)+$`)

// slug is the provider's own short code in a JSON error body, such as
// {"error":"client_not_allowed"}, or "".
func slug(text string) string {
	at := strings.Index(text, "{")
	if at < 0 {
		return ""
	}
	var body struct {
		Error json.RawMessage `json:"error"`
	}
	if json.NewDecoder(strings.NewReader(text[at:])).Decode(&body) != nil {
		return ""
	}
	var code string
	if json.Unmarshal(body.Error, &code) != nil {
		var nested struct {
			Code any    `json:"code"`
			Type string `json:"type"`
		}
		if json.Unmarshal(body.Error, &nested) != nil {
			return ""
		}
		if code, _ = nested.Code.(string); code == "" {
			code = nested.Type
		}
	}
	if len(code) > 40 || !slugPattern.MatchString(code) {
		return ""
	}
	return code
}

var messagePattern = regexp.MustCompile(`"message"\s*:\s*("(?:[^"\\]|\\.)*")`)

// ProviderWords is what a provider itself wrote in its JSON error body, with
// secrets hidden, or "". For who sets the provider up, never for a chat.
func ProviderWords(text string) string {
	match := messagePattern.FindStringSubmatch(text)
	if match == nil {
		return ""
	}
	var words string
	if json.Unmarshal([]byte(match[1]), &words) != nil {
		return ""
	}
	return Clean(words, 200)
}

// Code is the short reference to text for support: "HTTP 403
// client_not_allowed", "quá thời gian chờ". It is "" when text has none.
func Code(text string, status int) string {
	if status == 0 {
		status = Status(text)
	}
	if status == 0 {
		switch Classify(text, 0) {
		case Timeout:
			return "quá thời gian chờ"
		case Network:
			return "mất kết nối"
		}
		return slug(text)
	}
	return strings.TrimSpace(fmt.Sprintf("HTTP %d %s", status, slug(text)))
}

var (
	zaloCodePattern = regexp.MustCompile(`(?i)\bzalo (?:api )?(?:json )?error (?:code )?(-?\d+)`)
	// technicalPattern marks a provider's or library's own words, also inside
	// a sentence that starts in Vietnamese.
	technicalPattern = regexp.MustCompile(`(?i)\berror -?\d+|\bapi (?:json )?error|\b(?:failed|invalid|cancelled|exceeded|refused|timeout|connection)\b|\(status \d+|"\s*:|https?://`)
	vietnamese       = regexp.MustCompile(`[À-ỹĐđ]`)
)

// Written reports whether text was written for people already: the app's own
// Vietnamese sentences, without a technical error quoted in them.
func Written(text string) bool {
	return vietnamese.MatchString(text) && !technicalPattern.MatchString(text)
}

// sendReason explains why a chat service did not take a message, or returns "".
func sendReason(text string) string {
	lower := strings.ToLower(text)
	reason := ""
	match := zaloCodePattern.FindStringSubmatch(text)
	switch {
	case strings.Contains(lower, "refresh token zalo"), strings.Contains(lower, "zalo token refresh error"):
		return "Zalo OA đã hết phiên kết nối, vào trang Kênh kết nối lại"
	case strings.Contains(lower, "bot was blocked"):
		return "người nhận đã chặn bot Telegram"
	case strings.Contains(lower, "erp integration is not configured"):
		return "chưa cấu hình xong kết nối ERP"
	case match == nil:
	case match[1] == "-230", match[1] == "-232", strings.Contains(lower, "not interacted"):
		reason = "người nhận chưa nhắn Zalo OA gần đây nên Zalo không cho gửi"
	case match[1] == "-32", strings.Contains(lower, "reached limit call api"):
		reason = "Zalo OA đã hết lượt gửi tin"
	default:
		reason = "Zalo từ chối gửi tin (mã " + match[1] + ")"
	}
	if strings.Contains(lower, "already delivered") {
		if reason != "" {
			reason += ", "
		}
		reason += "một phần tin đã tới, kiểm tra trước khi gửi lại"
	}
	return reason
}

const reasonLimit = 300

// Reason is text as a short reason for staff. A sentence the app wrote stays
// as it is; anything else is put in words, or named only by its code.
func Reason(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return "chưa rõ nguyên nhân"
	}
	if Written(text) {
		return Clean(text, reasonLimit)
	}
	if reason := sendReason(text); reason != "" {
		return reason
	}
	if found := Diagnose(text, "", "", 0); found.Known {
		return strings.Join(found.Causes, "; ")
	}
	code := Code(text, 0)
	if code == "" && slugPattern.MatchString(text) {
		code = text
	}
	reason := "lỗi hệ thống chưa rõ nguyên nhân"
	if code != "" {
		reason = "lỗi hệ thống (mã " + code + ")"
	}
	// "lưu báo cáo: Error 1205...": the app's own words say what it was doing.
	if doing, _, ok := strings.Cut(text, ": "); ok && Written(doing) {
		return Clean(doing, reasonLimit) + ": " + reason
	}
	return reason
}

// Sentence is s with a capital first letter.
func Sentence(s string) string {
	r := []rune(s)
	if len(r) > 0 {
		r[0] = unicode.ToUpper(r[0])
	}
	return string(r)
}
