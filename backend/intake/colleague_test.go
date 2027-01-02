package intake

import (
	"testing"
	"time"
)

func TestColleague(t *testing.T) {
	now := time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)
	for name, test := range map[string]struct {
		in       Colleague
		yield    Yield
		answered bool
	}{
		"setting off":                             {Colleague{WroteAt: now.Add(-time.Minute), LastAt: now}, Speak, false},
		"setting off, staff answered":             {Colleague{WroteAt: now.Add(time.Minute), LastAt: now, Waited: true}, Speak, false},
		"a setting below zero":                    {Colleague{Minutes: -5, WroteAt: now.Add(time.Minute), LastAt: now}, Speak, false},
		"nobody wrote":                            {Colleague{Minutes: 30, LastAt: now}, Speak, false},
		"staff wrote a minute ago":                {Colleague{Minutes: 30, WroteAt: now.Add(-time.Minute), LastAt: now}, Wait, false},
		"staff wrote just inside the window":      {Colleague{Minutes: 30, WroteAt: now.Add(-30*time.Minute + time.Second), LastAt: now}, Wait, false},
		"staff wrote before the window":           {Colleague{Minutes: 30, WroteAt: now.Add(-30 * time.Minute), LastAt: now}, Speak, false},
		"no window is longer than what is known":  {Colleague{Minutes: 600, WroteAt: now.Add(-4 * time.Hour), LastAt: now}, Speak, false},
		"the person calls the bot":                {Colleague{Minutes: 30, WroteAt: now.Add(-time.Minute), LastAt: now, Called: true}, Now, false},
		"the person calls it long after":          {Colleague{Minutes: 30, WroteAt: now.Add(-time.Hour), LastAt: now, Called: true}, Speak, false},
		"waited, nobody answered":                 {Colleague{Minutes: 30, WroteAt: now.Add(-time.Minute), LastAt: now, Waited: true}, Speak, false},
		"waited, staff answered":                  {Colleague{Minutes: 30, WroteAt: now.Add(2 * time.Minute), LastAt: now, Waited: true}, Leave, true},
		"staff answered before the bot looked":    {Colleague{Minutes: 30, WroteAt: now.Add(20 * time.Second), LastAt: now}, Wait, true},
		"staff was writing as the message came":   {Colleague{Minutes: 30, WroteAt: now.Add(2 * time.Second), LastAt: now}, Wait, false},
		"waited, their words were to the earlier": {Colleague{Minutes: 30, WroteAt: now.Add(2 * time.Second), LastAt: now, Waited: true}, Speak, false},
		"called, and staff answered":              {Colleague{Minutes: 30, WroteAt: now.Add(time.Minute), LastAt: now, Called: true, Waited: true}, Speak, false},
	} {
		if yield, answered := test.in.Yield(), test.in.Answered(); yield != test.yield || answered != test.answered {
			t.Errorf("%s: yield %d answered %v, want %d and %v", name, yield, answered, test.yield, test.answered)
		}
	}
}
