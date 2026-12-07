package handlers

import (
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/salesmissions"
)

// A saved mission writes to the customer first only when the manager
// turned it on, it runs now, and no opening was tried yet; the sales test
// console never does here.
func TestStartOpeningOnlyWhenAsked(t *testing.T) {
	saved := runOpening
	t.Cleanup(func() { runOpening = saved })
	runs := 0
	runOpening = func(func()) { runs++ }
	cases := []struct {
		name string
		m    models.SalesMission
		want bool
	}{
		{"on and running", models.SalesMission{OpenFirst: true, Status: salesmissions.StatusActive}, true},
		{"off", models.SalesMission{Status: salesmissions.StatusActive}, false},
		{"waits for its start time", models.SalesMission{OpenFirst: true, Status: salesmissions.StatusScheduled}, false},
		{"already tried", models.SalesMission{OpenFirst: true, Status: salesmissions.StatusActive, OpeningStatus: salesmissions.OpeningFailed}, false},
		{"test console", models.SalesMission{OpenFirst: true, Status: salesmissions.StatusActive, Sandbox: true}, false},
	}
	for _, tc := range cases {
		runs = 0
		m := tc.m
		startOpening("t1", &m)
		if (runs == 1) != tc.want || (tc.want && m.OpeningStatus != salesmissions.OpeningSending) {
			t.Fatalf("%s: runs=%d status=%q", tc.name, runs, m.OpeningStatus)
		}
	}
	startOpening("t1", nil)
}
