package intake

import (
	"testing"

	"golang.org/x/text/unicode/norm"
)

func TestDecide(t *testing.T) {
	yes := func() bool { return true }
	never := func() bool { t.Error("asked for a pending question it does not need"); return false }
	rules := Rules{OpenKeywords: "chào bull; hello", EndKeywords: "tạm biệt", KeywordWithText: true}
	with := func(change func(*Rules)) Rules { r := rules; change(&r); return r }
	off := with(func(r *Rules) { r.KeywordWithText = false })
	empty := with(func(r *Rules) { r.OpenKeywords = " ; " })
	for _, tt := range []struct {
		name  string
		turn  Turn
		rules Rules
		want  Decision
	}{
		{"keyword alone opens with the welcome", Turn{Text: " Chào Bull ", Reopen: never}, rules, Decision{Welcome, true, ReasonOpenKeyword}},
		{"keyword and a question is answered", Turn{Text: "chào bull, khách KH01 còn nợ bao nhiêu", Reopen: never}, rules, Decision{Answer, true, ReasonKeywordAndText}},
		{"words after the keyword", Turn{Text: "Chào bull ơi, LS2 còn size L không"}, rules, Decision{Answer, true, ReasonKeywordAndText}},
		{"keyword and a question, switch off", Turn{Text: "chào bull ơi, LS2 còn size L không"}, off, Decision{Silent, false, ReasonNoSession}},
		{"keyword in the middle", Turn{Text: "em chào bull"}, rules, Decision{Silent, false, ReasonNoSession}},
		{"keyword inside a longer word", Turn{Text: "chào bullet"}, rules, Decision{Silent, false, ReasonNoSession}},
		{"a later message of the turn has it", Turn{Text: "alo\nchào bull, còn size L không", Parts: []string{"alo", "chào bull, còn size L không"}}, rules, Decision{Answer, true, ReasonKeywordAndText}},
		{"no keyword, closed", Turn{Text: "còn size L không"}, rules, Decision{Silent, false, ReasonNoSession}},
		{"no keyword, open", Turn{Text: "còn size L không", SessionOpen: true, Reopen: never}, rules, Decision{Answer, false, ReasonSessionOpen}},
		{"keyword and text, open", Turn{Text: "chào bull, còn size L không", SessionOpen: true}, rules, Decision{Answer, false, ReasonSessionOpen}},
		{"the bot waits for this answer", Turn{Text: "xong rồi", Reopen: yes}, rules, Decision{Answer, true, ReasonExpected}},
		{"channel without a keyword", Turn{Text: "còn size L không", Reopen: never}, empty, Decision{Answer, true, ReasonNoKeyword}},
		{"channel without a keyword that still needs one", Turn{Text: "còn size L không"}, with(func(r *Rules) { r.OpenKeywords, r.KeywordRequired = ";", true }), Decision{Silent, false, ReasonNoSession}},
		{"goodbye", Turn{Text: "tạm biệt", SessionOpen: true}, rules, Decision{Goodbye, false, ReasonEndKeyword}},
		{"goodbye to a closed chat", Turn{Text: "tạm biệt", Reopen: never}, rules, Decision{Silent, false, ReasonEndKeyword}},
		{"goodbye to a closed chat without a keyword", Turn{Text: "tạm biệt"}, empty, Decision{Silent, false, ReasonEndKeyword}},
		{"a word in both lists closes an open chat", Turn{Text: "hello", SessionOpen: true}, with(func(r *Rules) { r.EndKeywords, r.OpensFirst = "hello", true }), Decision{Goodbye, false, ReasonEndKeyword}},
		{"and opens a closed one where opening comes first", Turn{Text: "hello"}, with(func(r *Rules) { r.EndKeywords, r.OpensFirst = "hello", true }), Decision{Welcome, true, ReasonOpenKeyword}},
		{"but not elsewhere", Turn{Text: "hello"}, with(func(r *Rules) { r.EndKeywords = "hello" }), Decision{Silent, false, ReasonEndKeyword}},
		{"more than a goodbye", Turn{Text: "tạm biệt size M nha", SessionOpen: true}, rules, Decision{Answer, false, ReasonSessionOpen}},
		{"keyword in an open chat goes to the agent", Turn{Text: "hello", SessionOpen: true}, rules, Decision{Answer, false, ReasonSessionOpen}},
		{"or starts over", Turn{Text: "hello", SessionOpen: true}, with(func(r *Rules) { r.KeywordInSession = KeywordRestarts }), Decision{Welcome, true, ReasonOpenKeyword}},
		{"or is ignored", Turn{Text: "hello", SessionOpen: true}, with(func(r *Rules) { r.KeywordInSession = KeywordIgnored }), Decision{Silent, false, ReasonOpenKeyword}},
		{"group talk", Turn{Group: true, Text: "còn size L không", SessionOpen: true, Reopen: never}, rules, Decision{Silent, false, ReasonNotAddressed}},
		{"group, keyword and text is no call", Turn{Group: true, Text: "chào bull, còn size L không"}, rules, Decision{Silent, false, ReasonNotAddressed}},
		{"group, keyword alone", Turn{Group: true, Text: "chào bull"}, rules, Decision{Welcome, true, ReasonOpenKeyword}},
		{"group, no keyword set, still needs a call", Turn{Group: true, Text: "còn size L không"}, empty, Decision{Silent, false, ReasonNotAddressed}},
		{"group, called", Turn{Group: true, Text: "bot ơi còn size L không", Addressed: true}, rules, Decision{Answer, true, ReasonCalled}},
		{"group, read by the assistant", Turn{Group: true, Text: "còn size L không", Engaged: true, SessionOpen: true}, rules, Decision{Answer, false, ReasonSessionOpen}},
		{"group, tagged goodbye to a closed chat", Turn{Group: true, Text: "tạm biệt", Addressed: true}, with(func(r *Rules) { r.OpensFirst = true }), Decision{Answer, true, ReasonEndKeyword}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := Decide(tt.turn, tt.rules); got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestWords(t *testing.T) {
	const keywords = "Chào Bull; Hi Bull"
	for text, want := range map[string][2]bool{ // alone, at the start
		"chào bull":                  {true, true},
		norm.NFD.String("chào bull"): {true, true},
		"hi bull!":                   {false, true},
		"hi bull còn hàng không":     {false, true},
		"hi bullet":                  {false, false},
		"alo hi bull":                {false, false},
		"":                           {false, false},
	} {
		if got := [2]bool{Is(text, keywords), StartsWith(text, keywords)}; got != want {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
	for text, want := range map[string]bool{
		"Bull ơi FF399 còn không": true, "@Bull tra giúp đơn hôm qua": true, "nhờ bot tra công nợ khách này": true,
		"Trợ lý ơi giá FF800?": true, "ê trợ lý, check giúp": true, norm.NFD.String("trợ lý ơi"): true,
		"anh ơi FF399 chiều em giao nhé": false, "robot hút bụi": false, "bulletin": false, "bottle": false,
		"trợ lýx": false, "ábot": false, "": false,
	} {
		if got := CallsBot(text, " Bull ; ;bot;trợ lý "); got != want {
			t.Errorf("CallsBot(%q) = %v, want %v", text, got, want)
		}
	}
	if !CallsBot("bot ơi", "") || CallsBot("bull ơi", " ; ") {
		t.Error("a channel without names answers to bot")
	}
	if HasKeyword(" ; ") || HasKeyword("") || !HasKeyword(";hello") {
		t.Error("HasKeyword")
	}
}

func TestMode(t *testing.T) {
	for value, want := range map[string][2]bool{ // staff, customer
		"": {false, false}, "off": {false, false}, "on": {false, false}, "staff": {true, false}, " all ": {true, true},
	} {
		mode := ParseMode(value)
		if got := [2]bool{mode.For(true), mode.For(false)}; got != want {
			t.Errorf("%q: %v, want %v", value, got, want)
		}
	}
}
