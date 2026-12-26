package appchat

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// validChart is the smallest chart of each type.
func validChart(kind string) string {
	switch kind {
	case "scatter":
		return `{"type":"scatter","title":"T","series":[{"points":[{"x":1,"y":-2.5}]}]}`
	case "bubble":
		return `{"type":"bubble","title":"T","series":[{"points":[{"x":1,"y":2,"size":0,"label":"A"}]}]}`
	case "combo":
		return `{"type":"combo","title":"T","labels":["a","b"],"series":[{"name":"A","as":"column","values":[1,2]},{"name":"B","as":"line","values":[2,null]}]}`
	}
	return fmt.Sprintf(`{"type":%q,"title":"T","labels":["a","b","c"],"series":[{"values":[3,2,1]}]}`, kind)
}

func TestParseChartTakesEveryType(t *testing.T) {
	for _, kind := range ChartTypes {
		chart, err := ParseChart([]byte(validChart(kind)))
		if err != nil || chart.Type != kind {
			t.Errorf("%s: %+v, %v", kind, chart, err)
		}
	}
	chart, err := ParseChart([]byte(`{"type":"column","title":"  Doanh   thu ","stack":"none","note":"","labels":["T1"],"series":[{"as":"line","values":[1.5]}]}`))
	if err != nil || chart.Title != "Doanh thu" || chart.Stack != "" || chart.Series[0].As != "" || *chart.Series[0].Values[0] != 1.5 {
		t.Errorf("chart = %+v, %v", chart, err)
	}
}

func TestParseChartNamesWhatIsWrong(t *testing.T) {
	many := func(n int, item string) string { return strings.TrimSuffix(strings.Repeat(item+",", n), ",") }
	for name, c := range map[string]struct {
		raw  string
		want []string
	}{
		"no title and wrong count": {`{"type":"column","labels":["a","b"],"series":[{"name":"A","values":[1]},{"values":[1,2]}]}`,
			[]string{"thiếu title", "series[0] có 1 values nhưng labels có 2 mục", "series[1] thiếu name"}},
		"unknown type":        {`{"type":"treemap","title":"T","series":[]}`, []string{"type phải là một trong"}},
		"formatted number":    {`{"type":"pie","title":"T","labels":["a"],"series":[{"values":["1.200"]}]}`, []string{"phải là số JSON"}},
		"looks":               {`{"type":"pie","title":"T","color":"red","labels":["a"],"series":[{"values":[1]}]}`, []string{`không có tham số "color"`}},
		"two wholes":          {`{"type":"pie","title":"T","labels":["a"],"series":[{"name":"A","values":[1]},{"name":"B","values":[1]}]}`, []string{"từ 1 tới 1 series"}},
		"negative part":       {`{"type":"doughnut","title":"T","labels":["a","b"],"series":[{"values":[1,-1]}]}`, []string{"số âm"}},
		"negative percent":    {`{"type":"column","stack":"percent","title":"T","labels":["a","b"],"series":[{"values":[1,-1]}]}`, []string{"số âm"}},
		"negative area":       {`{"type":"area","stack":"stacked","title":"T","labels":["a","b"],"series":[{"values":[1,-1]}]}`, []string{"không chồng miền được"}},
		"all zero":            {`{"type":"pie","title":"T","labels":["a","b"],"series":[{"values":[0,0]}]}`, []string{"toàn số 0"}},
		"no number":           {`{"type":"line","title":"T","labels":["a","b"],"series":[{"values":[null,null]}]}`, []string{"không có số nào"}},
		"stacked lines":       {`{"type":"line","stack":"stacked","title":"T","labels":["a"],"series":[{"values":[1]}]}`, []string{"stack chỉ dùng"}},
		"combo without as":    {`{"type":"combo","title":"T","labels":["a"],"series":[{"values":[1]}]}`, []string{"series[0].as"}},
		"small radar":         {`{"type":"radar","title":"T","labels":["a","b"],"series":[{"values":[1,2]}]}`, []string{"ít nhất 3"}},
		"point without y":     {`{"type":"scatter","title":"T","series":[{"points":[{"x":1}]}]}`, []string{"cần cả x và y"}},
		"bubble without size": {`{"type":"bubble","title":"T","series":[{"points":[{"x":1,"y":1}]}]}`, []string{"cần size"}},
		"too many points":     {`{"type":"scatter","title":"T","series":[{"points":[` + many(ChartMaxPoints+1, `{"x":1,"y":1}`) + `]}]}`, []string{"tối đa 200 điểm"}},
		"too many labels":     {`{"type":"bar","title":"T","labels":[` + many(ChartMaxLabels+1, `"a"`) + `],"series":[{"values":[` + many(ChartMaxLabels+1, `1`) + `]}]}`, []string{"labels cần từ 1 tới 60"}},
		"long title":          {`{"type":"pie","title":"` + strings.Repeat("đ", chartTitleRunes+1) + `","labels":["a"],"series":[{"values":[1]}]}`, []string{"title dài quá"}},
		"huge number":         {`{"type":"line","title":"T","labels":["a"],"series":[{"values":[1.7e308]}]}`, []string{"số quá lớn"}},
		"huge point":          {`{"type":"scatter","title":"T","series":[{"points":[{"x":1,"y":-2e15}]}]}`, []string{"số quá lớn"}},
		"too many bars":       {`{"type":"column","title":"T","labels":[` + many(60, `"a"`) + `],"series":[` + many(3, `{"name":"A","values":[`+many(60, `1`)+`]}`) + `]}`, []string{"180 cột cạnh nhau"}},
		"two charts":          {validChart("pie") + validChart("pie"), []string{"một biểu đồ"}},
		"nothing":             {``, []string{"không đọc được"}},
	} {
		chart, err := ParseChart([]byte(c.raw))
		if err == nil {
			t.Errorf("%s: drawn as %+v", name, chart)
			continue
		}
		for _, want := range c.want {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %q lacks %q", name, err, want)
			}
		}
	}
	// Many faults do not fill the model's context.
	_, err := ParseChart([]byte(`{"type":"scatter","title":"T","series":[{"points":[` + many(150, `{}`) + `]}]}`))
	if err == nil || strings.Count(err.Error(), ";") != 12 || !strings.Contains(err.Error(), "và 138 lỗi khác") {
		t.Errorf("faults = %v", err)
	}
}

// largestChart takes the most room; it still fits the row and the MCP request (64 KB).
func largestChart() Chart {
	name := strings.Repeat("đ", chartNameRunes)
	value := 1234567.89
	chart := Chart{Type: "bubble", Title: name}
	for range ChartMaxPointsSeries {
		series := ChartSeries{Name: name}
		for range ChartMaxPoints / ChartMaxPointsSeries {
			series.Points = append(series.Points, ChartPoint{X: &value, Y: &value, Size: &value, Label: name})
		}
		chart.Series = append(chart.Series, series)
	}
	return chart
}

func TestLargestChartStaysSmall(t *testing.T) {
	raw, _ := json.Marshal(largestChart())
	if _, err := ParseChart(raw); err != nil || len(raw) > 48<<10 {
		t.Errorf("%d bytes, %v", len(raw), err)
	}
}

func TestTurnsTellOfCharts(t *testing.T) {
	small := `[` + validChart("pie") + `]`
	values := strings.TrimSuffix(strings.Repeat("1234567.891,", 480), ",")
	large := `[{"type":"heatmap","title":"Lớn \"]","labels":["a"],"series":[{"values":[` + values + `]}]},` + validChart("bar") + `]`
	turns := Turns([]models.AppChatMessage{
		{ID: "1", Role: RoleUser, Text: "Vẽ đi"},
		{ID: "2", Role: RoleAssistant, Status: Done, Charts: []byte(small)}, // no words
		{ID: "3", Role: RoleUser, Text: "Vẽ nữa"},
		{ID: "4", Role: RoleAssistant, Status: Done, Text: "Đây.", Charts: []byte(large)},
		{ID: "5", Role: RoleUser, Text: "Vẽ ba biểu đồ"},
		{ID: "6", Role: RoleAssistant, Status: Stopped, Charts: []byte(small)},
	}, nil, nil, time.Now())
	if len(turns) != 6 || !strings.HasPrefix(turns[5].Text, "(Câu này chưa trả lời xong.)\n[") || strings.Contains(turns[1].Text, "chưa trả lời xong") || !strings.Contains(turns[1].Text, `"values":[3,2,1]`) {
		t.Fatalf("turns = %+v", turns)
	}
	// Whole or not at all: never a part of its numbers.
	if last := turns[3].Text; !strings.HasPrefix(last, "Đây.\n[") || strings.Contains(last, "1234567") || !strings.Contains(last, `"Lớn \"]" (heatmap)`) || !strings.Contains(last, `"type":"bar"`) {
		t.Errorf("answer = %s", last)
	}
}
