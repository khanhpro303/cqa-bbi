package intake

import "time"

// A 1:1 chat is often answered by two: the bot, and a staff member who writes by
// hand on the same account. Once one has written, the bot lets them go on: it
// waits for them first (conversationturn.ContinuationWait) and answers what
// they leave. It never goes quiet for good, so nobody is left unanswered.

// ColleagueSetting is the channel setting that turns this on: for how many
// minutes after a staff member wrote by hand the bot lets them go first. 0, as
// when it was never set, is off.
const ColleagueSetting = "colleague_quiet_minutes"

// MaxColleagueMinutes is as long as every channel knows when staff last wrote.
const MaxColleagueMinutes = 180

// sameMoment: who writes this soon after a message was writing already, and
// answers an earlier one.
const sameMoment = 5 * time.Second

// Yield is what the bot does next to a staff member who writes by hand.
type Yield int

const (
	// Speak: nobody else is answering.
	Speak Yield = iota
	// Wait: a staff member may be. Give them time before the bot answers.
	Wait
	// Leave: they did, after the last message of the turn.
	Leave
	// Now: a staff member may be, but the person calls the bot. Answer at once,
	// with what waits already.
	Now
)

// Colleague is what a channel knows of the staff who write by hand in a 1:1
// chat when a turn comes.
type Colleague struct {
	// Minutes is the channel's ColleagueSetting.
	Minutes int
	// WroteAt is when one of them last wrote there by hand, zero when nobody
	// did lately, and LastAt when the last message of the turn was sent.
	WroteAt, LastAt time.Time
	// Waited: the turn has been waited for already.
	Waited bool
	// Called: the message asks for the bot itself (CallsBot, StartsWith).
	Called bool
}

// Yield applies the rules in order; the first that fits wins.
func (c Colleague) Yield() Yield {
	minutes := min(c.Minutes, MaxColleagueMinutes)
	switch {
	case minutes <= 0 || c.WroteAt.IsZero():
		return Speak
	case c.Waited:
		if c.Answered() {
			return Leave
		}
		return Speak
	case c.LastAt.Sub(c.WroteAt) >= time.Duration(minutes)*time.Minute:
		return Speak
	case c.Called:
		return Now
	}
	return Wait
}

// Answered reports whether a staff member wrote after the turn: the bot keeps
// to itself what it was about to say.
func (c Colleague) Answered() bool {
	return c.Minutes > 0 && !c.Called && c.WroteAt.After(c.LastAt.Add(sameMoment))
}
