package promotions

import (
	"context"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"
)

func TestCDPConditionRequiresConfirmationForIncompleteRule(t *testing.T) {
	roll := cdpRow{scope: "product", kind: "buy_gift", usage: "multiple", buyQty: 5, giftQty: 1,
		buySKUs: []byte(`["a2", " A1 ", "A2"]`), giftSKUs: []byte(`["B"]`), discountSKUs: []byte(`[]`),
		buyIDs: []byte(`[1, 2]`), giftIDs: []byte(`[3]`), discountIDs: []byte(`[]`)}
	when := func(row cdpRow, want bool) {
		t.Helper()
		got, err := row.condition()
		if err != nil || got.RequiresConfirmation != want {
			t.Fatalf("condition = %+v, %v", got, err)
		}
	}
	when(roll, false)
	roll.usage = "once"
	when(roll, true)
	roll.usage = "multiple"
	roll.hasNote = true
	when(roll, true)
	roll.hasNote = false
	roll.giftSKUs = []byte(`[]`)
	when(roll, true)
	roll.giftSKUs = []byte(`["B", "C"]`)
	when(roll, true)
	roll.giftSKUs = []byte(`{"malformed": 1}`)
	if _, err := roll.condition(); !errors.Is(err, ErrSourceUnavailable) {
		t.Fatalf("malformed targets = %v", err)
	}
}

func TestInvalidCDPConnectionKeepsErrorGeneric(t *testing.T) {
	source := NewCDPSource(`not a dsn value containing a secret`)
	_, err := source.Fetch(context.Background(), []string{"KM"})
	if err != ErrSourceUnavailable {
		t.Fatal("invalid source returned non-generic error")
	}
	if NewCDPSource(" ") != nil {
		t.Fatal("blank DSN configured a source")
	}
}

func TestCDPConnectionTimeoutBoundsStartup(t *testing.T) {
	t.Setenv("PGCONNECT_TIMEOUT", "0")
	for _, tt := range []struct {
		dsn  string
		want time.Duration
	}{
		{"host=localhost", 4 * time.Second},
		{"postgres://localhost/test?connect_timeout=200", 4 * time.Second},
		{"postgres://localhost/test?connect_timeout=2", 2 * time.Second},
	} {
		config, err := cdpConnectionConfig(tt.dsn)
		if err != nil || config.ConnectTimeout != tt.want {
			t.Errorf("connect_timeout = %v, err = %v, want %v", config.ConnectTimeout, err, tt.want)
		}
	}
}

func TestCDPReadOnlyFixture(t *testing.T) {
	dsn := os.Getenv("CQA_PROMOTIONS_FIXTURE_DSN")
	if dsn == "" {
		t.Skip("CQA_PROMOTIONS_FIXTURE_DSN local fixture not set")
	}
	source := NewCDPSource(dsn)
	codes := []string{"LIVE", "FUTURE", "INACTIVE", "DELETED", "EXPIRED", `X') OR ('1'='1`}
	programs, err := source.Fetch(context.Background(), codes)
	if err != nil || len(programs) != 2 || programs[0].ProgramCode != "LIVE" || programs[1].ProgramCode != "FUTURE" || !programs[1].StartsAt.After(time.Now()) {
		t.Fatalf("programs = %+v, err = %v", programs, err)
	}
	if !programs[1].Conditions[0].RequiresConfirmation {
		t.Fatal("supplemental terms must be confirmed")
	}
	conditions := programs[0].Conditions
	if len(conditions) != 2 || conditions[0].ConditionCode != "FIRST" || conditions[1].ConditionCode != "SECOND" ||
		!reflect.DeepEqual(conditions[0].BuySKUs, []string{"A1", "A2"}) || conditions[0].GiftQuantity != 1 {
		t.Fatalf("live conditions = %+v", conditions)
	}
	discovered, err := source.Fetch(context.Background(), nil)
	if err != nil || len(discovered) != 6 {
		t.Fatalf("discovery = %+v, %v", discovered, err)
	}
	byCode := make(map[string]Program, len(discovered))
	for _, program := range discovered {
		byCode[program.ProgramCode] = program
	}
	if byCode["LIVE"].SourceStatus != "active" || byCode["INACTIVE"].SourceStatus != "inactive" ||
		len(byCode["INACTIVE"].Conditions) != 1 || len(byCode["UNAPPROVED"].Conditions) != 1 ||
		len(byCode["DRAFT"].Conditions) != 0 || len(byCode["MALFORMED"].Conditions) != 0 {
		t.Fatalf("discovery statuses and conditions = %+v", byCode)
	}
	programs, err = source.Fetch(context.Background(), []string{"UNKNOWN"})
	if err != nil || len(programs) != 0 {
		t.Fatalf("empty filtered query = %+v, %v", programs, err)
	}
}
