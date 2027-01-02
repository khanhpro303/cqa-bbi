package chatmemory

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestHistoryKeepsTheNewestWithinTheLimits(t *testing.T) {
	start := time.Date(2027, 1, 2, 8, 0, 0, 0, time.UTC)
	at := func(i int) time.Time { return start.Add(time.Duration(i) * time.Minute) }
	var lines []Line
	for i := range 30 {
		lines = append(lines, Line{Speaker: "Khách", Text: fmt.Sprintf("tin %d", i), At: at(i)})
	}
	turns, since := History(lines)
	if len(turns) != HistoryMessages || turns[0].Text != "tin 10" || turns[19].Text != "tin 29" || !since.Equal(at(10)) {
		t.Fatalf("%d turns from %q to %q since %v", len(turns), turns[0].Text, turns[len(turns)-1].Text, since)
	}

	// What the OA sent by itself never takes the place of what was said.
	lines = lines[:20]
	for i := range 10 {
		lines = append(lines, Line{Speaker: "Bot", Text: fmt.Sprintf("báo %d", i), At: at(20 + i), Aside: true})
	}
	turns, _ = History(lines)
	if len(turns) != HistoryMessages+historyAside || turns[0].Text != "tin 0" || turns[20].Text != "báo 5" {
		t.Fatalf("with alerts: %d turns, %+v", len(turns), turns)
	}

	long := strings.Repeat("a", HistoryMessageRunes)
	turns, since = History([]Line{{Text: "đầu", At: at(0)}, {Text: long}, {Text: long}, {Text: long}, {Text: long}, {Text: long}, {Text: long, At: at(6)}})
	if len(turns) != 6 || turns[0].Text == "đầu" || since.Equal(at(0)) {
		t.Fatalf("budget: %d turns", len(turns))
	}
	if turns, _ := History([]Line{{Text: strings.Repeat("a", HistoryRunes+1)}}); len(turns) != 1 {
		t.Fatalf("one message over the budget is still read: %d", len(turns))
	}
	if turns, since := History(nil); turns != nil || !since.IsZero() {
		t.Fatalf("nothing = %v %v", turns, since)
	}
	if got := HistoryText(" FF800\n- đen 1tr9\n- trắng 2tr \n"); got != "FF800\n- đen 1tr9\n- trắng 2tr" {
		t.Fatalf("a price list lost its lines: %q", got)
	}
}
