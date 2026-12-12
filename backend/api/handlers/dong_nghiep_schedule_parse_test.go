package handlers

import (
	"slices"
	"sort"
	"testing"
	"time"
)

func TestParseDongNghiepScheduleReadsVietnameseDeadlines(t *testing.T) {
	local := time.FixedZone("ICT", 7*60*60)
	// Saturday 12/12/2026, 09:00 in Ho Chi Minh City.
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, local)
	at := func(day, hour, minute int) string {
		return time.Date(2026, 12, day, hour, minute, 0, 0, local).Format("15:04 02/01")
	}
	show := func(value *time.Time) string {
		if value == nil {
			return ""
		}
		return value.In(local).Format("15:04 02/01")
	}
	for _, tc := range []struct {
		text, due, remind string
		before            time.Duration
		every             int
	}{
		{text: "Hạn 15:00 hôm nay", due: at(12, 15, 0)},
		{text: "hạn 15h nhé", due: at(12, 15, 0)},
		{text: "trước 15h30", due: at(12, 15, 30)},
		{text: "xong trước 3h chiều", due: at(12, 15, 0)},
		{text: "hạn 3h", due: at(12, 15, 0)},
		{text: "8h sáng mai", due: at(13, 8, 0)},
		{text: "hạn 17:00 20/12", due: at(20, 17, 0)},
		{text: "hạn 20/12", due: at(20, 17, 0)},
		{text: "thứ 6 hạn 10h", due: at(18, 10, 0)},
		{text: "Thông báo KM2702 và KM2701 hạn 15:00", due: at(12, 15, 0)},
		{text: "gửi 2 hộp cho khách"},
		{text: "T123456789012 đã xong"},
		{text: "nhắc lúc 14:00, hạn 15:00", due: at(12, 15, 0), remind: at(12, 14, 0)},
		{text: "Nhắc việc @Mia hạn 17h", due: at(12, 17, 0)},
		{text: "Nhắc việc @Mia 17h", due: at(12, 17, 0)},
		{text: "nhắc trước 1h, hạn 17h", due: at(12, 17, 0), before: time.Hour},
		{text: "nhắc mỗi ngày lúc 9h", remind: at(12, 9, 0), every: 24 * 60},
		{text: "dự kiến 14:50 hôm nay", due: at(12, 14, 50)},
	} {
		t.Run(tc.text, func(t *testing.T) {
			spec := parseDongNghiepSchedule(tc.text, local, now, nil)
			if show(spec.Due) != tc.due || show(spec.Remind) != tc.remind || spec.RemindBefore != tc.before || spec.EveryMinutes != tc.every {
				t.Fatalf("spec = due %q remind %q before %v every %d", show(spec.Due), show(spec.Remind), spec.RemindBefore, spec.EveryMinutes)
			}
		})
	}
	previous := time.Date(2026, 12, 20, 17, 0, 0, 0, local)
	if spec := parseDongNghiepSchedule("15:00", local, now, &previous); show(spec.Due) != at(20, 15, 0) {
		t.Fatalf("hour correction moved the date: %s", show(spec.Due))
	}
}

func TestDongNghiepReminderAtMovesPastReminders(t *testing.T) {
	now := time.Date(2026, 12, 12, 7, 20, 0, 0, time.UTC)
	due := now.Add(25 * time.Minute)
	if at, dropped, problem := dongNghiepReminderAt(dongNghiepDraft{DueAt: &due}, now); at != nil || dropped || problem != "" {
		t.Fatalf("default reminder already passed = %v %v %q", at, dropped, problem)
	}
	explicit := now.Add(-time.Minute)
	if at, dropped, _ := dongNghiepReminderAt(dongNghiepDraft{DueAt: &due, RemindExplicit: &explicit}, now); at != nil || !dropped {
		t.Fatalf("past explicit reminder = %v %v", at, dropped)
	}
	daily := dongNghiepDraft{RemindExplicit: &explicit, ReminderEveryMinutes: 24 * 60}
	if at, _, _ := dongNghiepReminderAt(daily, now); at == nil || !at.Equal(explicit.Add(24*time.Hour)) {
		t.Fatalf("daily reminder = %v", at)
	}
	late := due.Add(time.Minute)
	if _, _, problem := dongNghiepReminderAt(dongNghiepDraft{DueAt: &due, RemindExplicit: &late}, now); problem == "" {
		t.Fatal("reminder after the deadline was accepted")
	}
	if at, _, _ := dongNghiepReminderAt(dongNghiepDraft{DueAt: &due, NoReminder: true}, now.Add(-time.Hour)); at != nil {
		t.Fatalf("reminder despite “không cần nhắc”: %v", at)
	}
}

func TestDongNghiepTagsMatchShortAndUnaccentedNames(t *testing.T) {
	directory := dongNghiepNameDirectory{exact: map[string]map[string]struct{}{}}
	for _, staff := range []struct{ name, id string }{
		{"Bbi Mia Mỹ Anh", "mia"}, {"Bbi - Châu Châu", "chau"}, {"Nguyễn Mai", "mai1"}, {"Trần Mai", "mai2"},
	} {
		directory.addExact(staff.name, staff.id)
		directory.addAliases(staff.name, staff.id)
	}
	users := func(tags []dongNghiepTag) []string {
		var out []string
		for _, tag := range tags {
			for id := range tag.users {
				out = append(out, id)
			}
		}
		sort.Strings(out)
		return out
	}
	for _, tc := range []struct {
		name, text string
		bare       bool
		want       []string
		rejected   bool
		content    bool
	}{
		{name: "full names", text: "Chào @Bbi Mia Mỹ Anh và @Bbi - Châu Châu. Hạn 15:00.", want: []string{"chau", "mia"}, content: true},
		{name: "short tag mid sentence", text: "Nhờ @Mia gọi khách S062 trước 17h", want: []string{"mia"}, content: true},
		{name: "unaccented tag", text: "@Chau báo khách KM2702", want: []string{"chau"}, content: true},
		{name: "two words of a name", text: "@mỹ anh, gửi báo giá", want: []string{"mia"}, content: true},
		{name: "e-mail is not a tag", text: "gửi báo cáo cho ketoan@bbi.vn", content: true},
		{name: "names only", text: "Giao việc cho @Mia và @Châu", want: []string{"chau", "mia"}},
		{name: "answer with bare names", text: "Mia và Châu", bare: true, want: []string{"chau", "mia"}},
		{name: "bare names need the question", text: "Mia và Châu", content: true},
		{name: "other text is not a name list", text: "nhớ gửi file cho khách", bare: true},
		{name: "shared first name", text: "@Mai gọi khách", rejected: true},
		{name: "pronoun alone", text: "@anh gọi khách", rejected: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tags, spans, err := matchDongNghiepTags(tc.text, directory, tc.bare)
			if (err != nil) != tc.rejected || !slices.Equal(users(tags), tc.want) {
				t.Fatalf("tags = %v, %v", users(tags), err)
			}
			if !tc.rejected && !tc.bare && dongNghiepHasContent(tc.text, spans) != tc.content {
				t.Fatalf("content = %v", !tc.content)
			}
		})
	}
}

func TestDongNghiepTurnClassification(t *testing.T) {
	for _, tc := range []struct {
		text                                       string
		assignment, lookup, progress, bareProgress bool
	}{
		{text: "Chào @Bbi Mia Mỹ Anh và @Bbi - Châu Châu. Hạn thông báo khách về 3 CTKM KM2702, KM2701, KM2612 (file PDF) là 15:00 hôm nay. Hai bạn đã báo khách mình phụ trách chưa?", assignment: true, lookup: true},
		{text: "Nhờ @Mia gọi lại khách S062 trước 17h", assignment: true},
		{text: "gửi báo cáo cho ketoan@bbi.vn"},
		{text: "@Mia ơi gửi 2 hộp mẫu"},
		{text: "Việc KM2702 tới đâu rồi?", lookup: true},
		{text: "Đơn hàng S062 tới đâu rồi?"},
		{text: "KM2702 là chương trình gì?"},
		{text: "T123456789012 đã xong", progress: true},
		{text: "Em xong rồi ạ", bareProgress: true},
		{text: "chưa xong, dự kiến 14:50", bareProgress: true},
		{text: "Mia xong chưa?"},
		{text: "xong rồi, cảm ơn bạn. Còn giá FF399 thì sao?"},
	} {
		t.Run(tc.text, func(t *testing.T) {
			req := personalZaloChatbotRequest{Text: tc.text}
			assignment := dongNghiepLooksLikeAssignment(req, tc.text)
			lookup := looksLikeDongNghiepLookup(tc.text)
			progress := dongNghiepLooksLikeProgress(tc.text)
			bare := dongNghiepLooksLikeBareProgress(tc.text)
			if assignment != tc.assignment || lookup != tc.lookup || progress != tc.progress || bare != tc.bareProgress {
				t.Fatalf("assignment=%v lookup=%v progress=%v bare=%v", assignment, lookup, progress, bare)
			}
		})
	}
	for text, want := range map[string]string{
		"Giao việc": "confirm", "giao việc nhé!": "confirm", "Giao việc.": "confirm", "OK giao việc": "confirm", "OK": "", "Đồng ý ạ": "",
		"Hủy": "cancel", "thôi": "cancel", "giao việc cho Mia": "", "ok, thêm file nữa": "",
	} {
		if got := dongNghiepCommand(text); got != want {
			t.Fatalf("dongNghiepCommand(%q) = %q, want %q", text, got, want)
		}
	}
}
