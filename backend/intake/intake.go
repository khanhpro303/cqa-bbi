// Package intake is the one place that decides what happens to a chat message
// before an agent reads it: whether the chat is open, and whether the bot
// speaks. Every channel asks it the same question and keeps only what is its
// own: how messages arrive, where its sessions are stored, how it replies.
//
// Nothing here reads a database or calls a model, so each rule is checked by a
// table of messages.
package intake

// Action is what the channel does with a message.
type Action int

const (
	// Silent: the bot says nothing. The message is still kept, and still goes
	// through what records work, complaints and orders.
	Silent Action = iota
	// Welcome: send the opening words; the message is only the keyword.
	Welcome
	// Goodbye: close the session and say so.
	Goodbye
	// Answer: the agent reads the message.
	Answer
)

// Reason names the rule that decided, in the same words on every channel.
type Reason string

const (
	ReasonEndKeyword     Reason = "end_keyword"
	ReasonOpenKeyword    Reason = "open_keyword"
	ReasonNotAddressed   Reason = "not_addressed"
	ReasonNoSession      Reason = "no_session"
	ReasonSessionOpen    Reason = "session_open"
	ReasonKeywordAndText Reason = "open_keyword_and_text"
	ReasonCalled         Reason = "called"
	ReasonExpected       Reason = "expected_reply"
	ReasonNoKeyword      Reason = "no_keyword_set"
)

// Turn is what a channel knows about a message.
type Turn struct {
	Group bool
	Text  string
	// Parts are the messages of a turn that was collected from several.
	Parts []string
	// Addressed: the message calls or tags the bot.
	Addressed bool
	// Engaged: a group message the channel takes as meant for the bot without
	// a call, as group assistant mode does.
	Engaged     bool
	SessionOpen bool
	// Reopen reports whether a closed 1:1 chat answers this message without
	// the opening keyword: the sender replies to something the bot is waiting
	// to hear. It is asked only when that decides.
	Reopen func() bool
}

// KeywordInSession is what the opening keyword alone does while the session
// is already open. Each channel keeps its own way.
type KeywordInSession int

const (
	// KeywordToAgent hands it to the agent like any other message.
	KeywordToAgent KeywordInSession = iota
	// KeywordRestarts starts a new session and sends the opening words again.
	KeywordRestarts
	// KeywordIgnored says nothing.
	KeywordIgnored
)

// Rules are a channel's settings for the sender of the turn.
type Rules struct {
	// OpenKeywords and EndKeywords are separated by ";". Without an opening
	// keyword a 1:1 chat needs none, unless KeywordRequired keeps it closed.
	OpenKeywords    string
	EndKeywords     string
	KeywordRequired bool
	// KeywordWithText: in a 1:1 chat, a message that starts with the opening
	// keyword opens the session and is answered. Off, only the keyword alone
	// opens it.
	KeywordWithText  bool
	KeywordInSession KeywordInSession
	// OpensFirst: a closed chat looks for a way to open before it reads an end
	// keyword. A word that is in both lists opens it, and a goodbye that tags
	// the bot in a group gets one back. Otherwise an end keyword always wins.
	OpensFirst bool
}

// Decision is what to do with a turn. Opens means the session starts with it.
type Decision struct {
	Action Action
	Opens  bool
	Reason Reason
}

// ForBot reports whether the turn can reach the bot at all. In a group only a
// message that calls it, or that the channel takes as meant for it, does.
func (t Turn) ForBot() bool { return !t.Group || t.Addressed || t.Engaged }

// Decide applies the rules in order; the first that fits wins.
func Decide(t Turn, r Rules) Decision {
	opening := Is(t.Text, r.OpenKeywords)
	opensFirst := r.OpensFirst && !t.SessionOpen
	if Is(t.Text, r.EndKeywords) && !(opensFirst && opening) {
		switch {
		case t.SessionOpen:
			return Decision{Action: Goodbye, Reason: ReasonEndKeyword}
		case opensFirst && (t.Addressed || t.Engaged || t.reopens()):
			return Decision{Action: Answer, Opens: true, Reason: ReasonEndKeyword}
		}
		return Decision{Reason: ReasonEndKeyword}
	}
	if opening && (!t.SessionOpen || r.KeywordInSession != KeywordToAgent) {
		if t.SessionOpen && r.KeywordInSession == KeywordIgnored {
			return Decision{Reason: ReasonOpenKeyword}
		}
		return Decision{Action: Welcome, Opens: true, Reason: ReasonOpenKeyword}
	}
	switch {
	case !t.ForBot():
		return Decision{Reason: ReasonNotAddressed}
	case t.SessionOpen:
		return Decision{Action: Answer, Reason: ReasonSessionOpen}
	case t.Group:
		return Decision{Action: Answer, Opens: true, Reason: ReasonCalled}
	case !HasKeyword(r.OpenKeywords) && !r.KeywordRequired:
		return Decision{Action: Answer, Opens: true, Reason: ReasonNoKeyword}
	case r.KeywordWithText && t.startsWith(r.OpenKeywords):
		return Decision{Action: Answer, Opens: true, Reason: ReasonKeywordAndText}
	case t.reopens():
		return Decision{Action: Answer, Opens: true, Reason: ReasonExpected}
	}
	return Decision{Reason: ReasonNoSession}
}

func (t Turn) reopens() bool { return !t.Group && t.Reopen != nil && t.Reopen() }

func (t Turn) startsWith(keywords string) bool {
	if StartsWith(t.Text, keywords) {
		return true
	}
	for _, part := range t.Parts {
		if StartsWith(part, keywords) {
			return true
		}
	}
	return false
}
