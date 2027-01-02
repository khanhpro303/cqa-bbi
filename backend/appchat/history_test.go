package appchat

import (
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestTurnsTellWhatBecameOfActions(t *testing.T) {
	now := time.Now()
	messages := []models.AppChatMessage{
		{ID: "0", Role: RoleAssistant, Text: "câu trả lời mất câu hỏi"},
		{ID: "1", Role: RoleUser, Text: "Đặt 2 mũ cho anh Huy"},
		{ID: "2", Role: RoleAssistant, Text: "Thẻ đang chờ bạn xác nhận."},
		{ID: "3", Role: RoleUser, Text: "Còn đơn kia?"},
		{ID: "4", Role: RoleAssistant, Status: Stopped},
	}
	actions := []models.AppChatAction{
		{MessageID: "2", Status: Succeeded, Result: "Đã tạo đơn ĐH1", ExpiresAt: now},
		{MessageID: "2", Status: Pending, ExpiresAt: now.Add(-time.Second)},
	}
	turns := Turns(messages, actions, func(models.AppChatAction) string { return "Đơn" }, now)
	if len(turns) != 4 || turns[0].Speaker != "Khách" || turns[3].Speaker != "Bot" || turns[3].Text == "" {
		t.Fatalf("turns = %+v", turns)
	}
	for _, want := range []string{"đã thực hiện", "Đã tạo đơn ĐH1", "đã hết hạn, chưa thực hiện"} {
		if !strings.Contains(turns[1].Text, want) {
			t.Errorf("answer lacks %q: %s", want, turns[1].Text)
		}
	}
}

func TestNotesAreTheLastOnesOfTheMessage(t *testing.T) {
	now := time.Now()
	actions := []models.AppChatAction{{MessageID: "khác", Status: Succeeded, Result: "không phải ở đây"}}
	for i := range messageNotes + 2 {
		actions = append(actions, models.AppChatAction{MessageID: "2", Status: Succeeded, Result: "việc số " + string(rune('a'+i))})
	}
	notes := Notes(actions, "2", func(models.AppChatAction) string { return "Đơn" }, now)
	if strings.Count(notes, "[Thao tác") != messageNotes || !strings.Contains(notes, "Còn 2 thao tác") || strings.Contains(notes, "việc số b") || !strings.Contains(notes, "việc số c") || strings.Contains(notes, "không phải") {
		t.Errorf("notes = %s", notes)
	}
	if none := Notes(actions, "3", nil, now); none != "" {
		t.Errorf("notes of another message = %s", none)
	}
}

func TestTurnsKeepWithinBudget(t *testing.T) {
	var messages []models.AppChatMessage
	for range 10 {
		messages = append(messages, models.AppChatMessage{Role: RoleUser, Text: strings.Repeat("đ", 9000)}, models.AppChatMessage{Role: RoleAssistant, Text: strings.Repeat("à", 9000)})
	}
	total := 0
	turns := Turns(messages, nil, nil, time.Now())
	for _, turn := range turns {
		total += len([]rune(turn.Text))
	}
	if total > chatmemory.HistoryRunes || len(turns) < 4 || turns[0].Speaker != "Khách" {
		t.Errorf("%d turns, %d characters", len(turns), total)
	}
}
