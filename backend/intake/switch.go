package intake

import "strings"

// Mode says for whom a part of the shared intake is on. Each part is turned on
// for staff first and for everyone once it has proved itself; off is how the
// channels worked before.
type Mode string

const (
	Off   Mode = "off"
	Staff Mode = "staff"
	All   Mode = "all"
)

// SessionSetting keeps the Mode of opening and closing chats (AppSetting):
//   - a 1:1 message that starts with the opening keyword opens the chat and is
//     answered;
//   - with All, a Zalo OA whose opening keyword is empty needs none, as on
//     personal Zalo. Until then it uses the system's default keyword.
const SessionSetting = "intake_session"

// ParseMode reads a stored value. Anything unknown, or never set, is Off.
func ParseMode(value string) Mode {
	switch mode := Mode(strings.TrimSpace(value)); mode {
	case Staff, All:
		return mode
	}
	return Off
}

// For reports whether the part is on for this sender.
func (m Mode) For(staff bool) bool { return m == All || (m == Staff && staff) }
