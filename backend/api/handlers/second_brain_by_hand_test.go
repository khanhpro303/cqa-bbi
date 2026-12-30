package handlers

import (
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/drivekb"
)

// A line that the app cannot add is never shown as one that it will add, and
// the person gets it to add by hand.
func TestSecondBrainShowsALineToAddByHandMySQL(t *testing.T) {
	b := secondBrain{person: workspacePerson{tenantID: newTaskERPFixture(t, nil).tenant}}
	const line = "- [[Đổi trả]] — cách đổi"
	d := drivekb.Draft{DriveNoteDraft: models.DriveNoteDraft{IsNew: true, Path: "a/Đổi trả.md", Preview: "Đổi trong 7 ngày", IndexLine: line, MapHeading: "Kho", MapLine: line}}
	if got := b.zaloNoteText(d); !strings.Contains(got, "INDEX.md không có mục dạng danh sách nên app không tự thêm được. Sau khi lưu, cần thêm tay dòng:\n"+line) ||
		strings.Contains(got, "Thêm vào INDEX.md") || !strings.Contains(got, "Thêm vào MOC.md, mục Kho:\n"+line) {
		t.Errorf("on Zalo: %q", got)
	}
	for _, field := range appChatNoteCard(d).Fields {
		if byHand := strings.Contains(field.Value, "thêm tay"); (field.Key == "index_line") != byHand || (byHand && !strings.HasSuffix(field.Value, "\n"+line)) {
			t.Errorf("on the card: %+v", field)
		}
	}
	d.Status, d.Done, d.Skipped = models.NoteSaved, models.KnowledgeTagList{drivekb.StepNote, drivekb.StepMap, drivekb.StepLog, drivekb.StepLoad}, models.KnowledgeTagList{drivekb.StepIndex + ": no_list"}
	if got := savedNote(d.DriveNoteDraft); !strings.Contains(got, "Chưa ghi được vào INDEX.md vì file này không có mục dạng danh sách. Dòng cần thêm tay: "+line) {
		t.Errorf("saved: %q", got)
	}
}
