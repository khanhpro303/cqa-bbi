package engine

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func decodeAny(t *testing.T, raw string) interface{} {
	t.Helper()
	var v interface{}
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestInternalWorkAlertSettingsDefaultsOff(t *testing.T) {
	for _, metadata := range []string{"", "{}", "not json", `{"internal_work_alerts":"yes"}`} {
		s := ParseInternalWorkAlertSettings(metadata)
		if s.Enabled || !s.NotifyAssignee || s.AlsoGroup || s.IncludeHandover {
			t.Fatalf("metadata %q: got %+v, want off with notify_assignee on", metadata, s)
		}
	}
	s := ParseInternalWorkAlertSettings(`{"internal_work_alerts":{"enabled":true,"notify_assignee":false,"default_group_id":"g1","streams":[{"key":"kho","name":"Kho","group_id":"g2","staff_id":"w1"}]}}`)
	if !s.Enabled || s.NotifyAssignee || s.DefaultGroupID != "g1" || len(s.Streams) != 1 || s.Streams[0].StaffID != "w1" {
		t.Fatalf("parsed %+v", s)
	}
}

func TestNormalizeInternalWorkAlertSettings(t *testing.T) {
	good := `{"enabled":true,"streams":[{"key":"kho","name":" Kho ","description":"soạn hàng","group_id":"g"},{"key":"","name":"  "}]}`
	s, err := NormalizeInternalWorkAlertSettings(decodeAny(t, good))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Streams) != 1 || s.Streams[0].Name != "Kho" || !s.NotifyAssignee {
		t.Fatalf("normalized %+v", s)
	}
	for _, bad := range []string{
		`[]`,
		`{"enabled":"yes"}`,
		`{"streams":{}}`,
		`{"streams":[{"key":"Kho Hàng","name":"Kho"}]}`,
		`{"streams":[{"key":"kho","name":"Kho"},{"key":"kho","name":"Kho 2"}]}`,
		`{"default_group_id":12}`,
		`{"default_group_id":"oa","default_personal_zalo_group_id":"123"}`,
		`{"default_personal_zalo_group_id":123}`,
		`{"streams":[{"key":"kho","name":"Kho","group_id":"oa","personal_zalo_group_id":"123"}]}`,
		`{"streams":[{"key":"kho","name":"Kho","personal_zalo_group_id":123}]}`,
		`{"streams":[` + strings.Repeat(`{"key":"a","name":"A"},`, MaxInternalWorkStreams) + `{"key":"b","name":"B"}]}`,
	} {
		if _, err := NormalizeInternalWorkAlertSettings(decodeAny(t, bad)); err == nil {
			t.Errorf("%s: want an error", bad)
		}
	}
	if s, err := NormalizeInternalWorkAlertSettings(nil); err != nil || s.Enabled || s.Streams == nil {
		t.Fatalf("nil = %+v, %v", s, err)
	}
}

func TestInternalWorkAlertGroupParity(t *testing.T) {
	for _, personal := range []bool{false, true} {
		settings := InternalWorkAlertSettings{DefaultStaffID: "default-employee", NotifyAssignee: true}
		stream := InternalWorkStream{Name: "Kho"}
		if personal {
			settings.DefaultPersonalZaloGroupID, stream.PersonalZaloGroupID = "101", "102"
		} else {
			settings.DefaultGroupID, stream.GroupID = "101", "102"
		}
		for _, chosen := range []*InternalWorkStream{nil, {}, &stream} {
			people, group := planInternalWorkAlert(settings, chosen, models.CustomerCase{AssigneeWhitelistID: "tagged"})
			expected, count := "101", 2
			if chosen == &stream {
				expected, count = "102", 1
			}
			if len(people) != count || people[0].StaffID != "tagged" || group.GroupID+group.PersonalZaloGroupID != expected ||
				(group.PersonalZaloGroupID != "") != personal {
				t.Fatalf("personal=%t, stream=%+v: got %+v, %+v", personal, chosen, people, group)
			}
		}
	}
}

func TestPlanInternalWorkAlert(t *testing.T) {
	settings := InternalWorkAlertSettings{Enabled: true, NotifyAssignee: true, DefaultGroupID: "g-default", DefaultStaffID: "w-default"}
	kho := InternalWorkStream{Key: "kho", Name: "Kho", GroupID: "g-kho"}
	giao := InternalWorkStream{Key: "giao", Name: "Giao", StaffID: "w-giao", GroupID: "g-giao"}
	empty := InternalWorkStream{Key: "khac", Name: "Khác"}
	assigned := models.CustomerCase{AssigneeWhitelistID: "w-chau", AssigneeID: "u-chau"}

	cases := []struct {
		name     string
		settings InternalWorkAlertSettings
		stream   *InternalWorkStream
		work     models.CustomerCase
		people   []string
		group    string
	}{
		{"assignee first, then the stream group", settings, &kho, assigned, []string{"assignee:w-chau"}, "g-kho"},
		{"no assignee: stream employee", settings, &giao, models.CustomerCase{}, []string{"staff:w-giao"}, "g-giao"},
		{"no assignee, stream with a group only", settings, &kho, models.CustomerCase{}, nil, "g-kho"},
		{"stream without recipients uses the defaults", settings, &empty, models.CustomerCase{}, []string{"staff:w-default"}, "g-default"},
		{"no stream uses the defaults", settings, nil, assigned, []string{"assignee:w-chau", "staff:w-default"}, "g-default"},
		{"assignee off", InternalWorkAlertSettings{Enabled: true, DefaultGroupID: "g-default"}, nil, assigned, nil, "g-default"},
	}
	for _, tc := range cases {
		people, group := planInternalWorkAlert(tc.settings, tc.stream, tc.work)
		var got []string
		for _, p := range people {
			got = append(got, p.Kind+":"+p.StaffID)
		}
		if strings.Join(got, ",") != strings.Join(tc.people, ",") || group.GroupID != tc.group || group.Kind != "group" {
			t.Errorf("%s: people=%v group=%+v; want %v %q", tc.name, got, group, tc.people, tc.group)
		}
	}
}

func TestParseInternalWorkStream(t *testing.T) {
	streams := []InternalWorkStream{{Key: "kho", Name: "Kho"}, {Key: "giao", Name: "Giao"}}
	for raw, want := range map[string]string{
		`{"stream":"giao"}`:                   "giao",
		"```json\n{\"stream\": \"kho\"}\n```": "kho",
		`{"stream":"ke_toan"}`:                "",
		`{"stream":""}`:                       "",
		`kho`:                                 "",
	} {
		if got := parseInternalWorkStream(raw, streams); got != want {
			t.Errorf("%q: got %q, want %q", raw, got, want)
		}
	}
}

func TestInternalWorkAlertTemplate(t *testing.T) {
	p, ok := LookupTaskPrompt(PromptInternalWorkAlert)
	if !ok || p.Kind != TaskKindMessage || p.Group != "internal_work" {
		t.Fatalf("message template not registered: %+v", p)
	}
	at := time.Date(2026, 12, 5, 15, 20, 0, 0, time.UTC)
	work := models.CustomerCase{ID: "case-1", WorkRef: "a1b2c3", Title: "Soạn 2 áo FF399", Detail: "Khách lấy lúc 16h",
		AssigneeName: "Châu", AssigneeWhitelistID: "w-chau", ReporterName: "Anh Tuấn"}

	dm := renderInternalWorkAlert(p.Instructions, work, "Zalo OA BBI", "Nhóm Đại lý", "Kho", "assignee", at)
	for _, want := range []string{"Việc #a1b2c3", "Bạn được giao việc này.", "Luồng: Kho", "Việc: Soạn 2 áo FF399",
		"Chi tiết: Khách lấy lúc 16h", "Người phụ trách: Châu", "Từ: Nhóm Đại lý", "Người nhắn: Anh Tuấn", "Kênh: Zalo OA BBI", "15:20 05/12/2026"} {
		if !strings.Contains(dm, want) {
			t.Fatalf("assignee message lacks %q:\n%s", want, dm)
		}
	}
	if strings.Contains(dm, "Chưa có người phụ trách") || strings.Contains(dm, "{") {
		t.Fatalf("assignee message:\n%s", dm)
	}

	work.AssigneeName, work.AssigneeWhitelistID, work.ReporterName, work.Detail = "", "", "", work.Title
	group := renderInternalWorkAlert(p.Instructions, work, "Zalo OA BBI", "Chat riêng", "", "group", at)
	if !strings.Contains(group, "Chưa có người phụ trách") {
		t.Fatalf("group message should ask for an assignee:\n%s", group)
	}
	for _, unwanted := range []string{"Bạn được giao", "Luồng:", "Chi tiết:", "Người phụ trách:", "Người nhắn:"} {
		if strings.Contains(group, unwanted) {
			t.Fatalf("group message should not show %q:\n%s", unwanted, group)
		}
	}
}

func TestInternalWorkStreamPromptKeepsJSONContract(t *testing.T) {
	p, ok := LookupTaskPrompt(PromptInternalWorkStream)
	if !ok || !strings.Contains(p.Format, `{"stream":`) || strings.Contains(p.Instructions, `{"stream":`) {
		t.Fatalf("stream prompt must keep its JSON contract in the fixed format: %+v", p)
	}
	if p.AllowsCustomRules() {
		t.Fatal("a classifier prompt must not take custom rules")
	}
}
