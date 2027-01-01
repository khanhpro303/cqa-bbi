package engine

import (
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/workdeadline"
)

// A channel without due times keeps exactly the classifier prompt it had.
func TestInternalWorkPromptWithoutDeadlines(t *testing.T) {
	var off *internalWorkDueRules
	got := BuildTaskPrompt("", PromptInternalWork, off.promptVars())
	if strings.Contains(got, "{{") || strings.Contains(got, "due_") || strings.Contains(got, "Hạn của việc") {
		t.Fatalf("prompt = %s", got)
	}
	want := `để existing là 0.
Trả đúng một JSON object {"action":"create|update|ignore","existing":0,"assignee":0,"assignment_evidence":"","title":"","detail":"","evidence":""}. Dùng 0 khi không chọn.`
	if !strings.HasSuffix(strings.TrimSpace(got), want) || off.promptInput("") != "" {
		t.Fatalf("the prompt ends with %q", got[len(got)-len(want)-40:])
	}

	on := &internalWorkDueRules{now: time.Date(2027, 1, 5, 3, 0, 0, 0, time.UTC)}
	got = BuildTaskPrompt("", PromptInternalWork, on.promptVars())
	for _, level := range []string{workdeadline.LevelUrgent, workdeadline.LevelSameDay, workdeadline.LevelNormal, workdeadline.LevelLong, workdeadline.LevelNone} {
		if !strings.Contains(got, "\n"+level+": ") {
			t.Errorf("the prompt does not explain %s", level)
		}
	}
	if strings.Contains(got, "{{") || !strings.Contains(got, `"evidence":"","due_level":"","due_reason":"","due_stated":"","due_quote":""}.`) {
		t.Fatalf("prompt = %s", got)
	}
	if line := on.promptInput(""); !strings.Contains(line, "10:00") || !strings.Contains(line, "05") {
		t.Fatalf("now = %q", line)
	}
}

// Wrong types lose their field, never the work.
func TestParseInternalWorkDue(t *testing.T) {
	for _, tt := range []struct {
		raw  string
		want internalWorkDue
	}{
		{`{"due_level":" khan ","due_reason":"Khách chờ","due_stated":"2027-01-06 15:00","due_quote":"3h chiều mai"}`,
			internalWorkDue{Level: "khan", Reason: "Khách chờ", Stated: "2027-01-06 15:00", Quote: "3h chiều mai"}},
		{`{"due_level":3,"due_reason":null,"due_stated":{"at":1},"due_quote":["x"]}`, internalWorkDue{}},
		{`{"action":"create"}`, internalWorkDue{}},
	} {
		if got := parseInternalWorkDue(tt.raw); got != tt.want {
			t.Errorf("%s = %+v", tt.raw, got)
		}
	}
	decision, err := parseInternalWorkDecision(`{"action":"create","existing":0,"title":"Kiểm tồn FF901","detail":"Kiểm tồn","evidence":"kiểm tồn FF901","due_level":["khan"]}`,
		InternalWorkTurn{Text: "kiểm tồn FF901 giúp em"}, nil, nil)
	if err != nil || decision.Action != "create" || decision.Due != (internalWorkDue{}) {
		t.Fatalf("decision = %+v, %v", decision, err)
	}
}

func TestInternalWorkAutoDeadlineSetting(t *testing.T) {
	for raw, want := range map[string]bool{
		``: false, `{}`: false, `{"internal_work_alerts":{"enabled":true}}`: false,
		`{"internal_work_alerts":{"auto_deadline":true}}`:                  true,
		`{"internal_work_alerts":{"enabled":true,"auto_deadline":"true"}}`: false,
	} {
		if got := ParseInternalWorkAlertSettings(raw).AutoDeadline; got != want {
			t.Errorf("%s = %v", raw, got)
		}
	}
}

func TestDueQuoteComesFromTheMessage(t *testing.T) {
	const text = "Trước 3h chiều mai gửi báo giá giúp em nhé"
	for quote, want := range map[string]bool{
		"trước 3h chiều mai":          true,
		"Trước 3h chiều ngày mai":     true, // tidied by the model
		"trước 15:00 chiều mai":       true,
		"trong sáng thứ Sáu tuần này": false, // from an earlier message
		"":                            false,
		"…":                           false,
	} {
		if got := dueQuoteFromTurn(text, quote); got != want {
			t.Errorf("%q = %v, want %v", quote, got, want)
		}
	}
}
