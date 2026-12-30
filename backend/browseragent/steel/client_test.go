package steel_test

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/browseragent/steel"
	"github.com/vietbui/chat-quality-agent/browseragent/steel/steeltest"
)

func TestBrowserLifecycleAndRefusals(t *testing.T) {
	server := steeltest.New(t)
	client, ctx := server.Client, t.Context()
	if err := client.Check(ctx, "wrong"); !errors.Is(err, steel.ErrKey) {
		t.Fatal(err)
	}
	if err := client.Check(ctx, steeltest.Key); err != nil {
		t.Fatal(err)
	}
	session, err := client.Create(ctx, steeltest.Key, steel.Options{Timeout: time.Hour, SaveProfile: true})
	if err != nil || !session.Live() || session.ProfileID == "" || server.Browsers()[0].TimeoutMS != 3600000 {
		t.Fatalf("%+v %v", session, err)
	}
	if err := client.Navigate(ctx, steeltest.Key, session.ID, "https://erp.example.org/login"); err != nil || server.Browsers()[0].Page != "https://erp.example.org/login" {
		t.Fatal(err)
	}
	if err := client.Release(ctx, steeltest.Key, session.ID); err != nil {
		t.Fatal(err)
	}
	if session, err = client.Get(ctx, steeltest.Key, session.ID); err != nil || session.Live() {
		t.Fatalf("%+v %v", session, err)
	}
	saved := steel.Options{Timeout: time.Hour, ProfileID: session.ProfileID}
	if _, err := client.Create(ctx, steeltest.Key, saved); !errors.Is(err, steel.ErrBusy) {
		t.Fatal("a profile that Steel still saves is not ready", err)
	}
	saved.ProfileID = "gone"
	if _, err := client.Create(ctx, steeltest.Key, saved); !errors.Is(err, steel.ErrProfile) {
		t.Fatal(err)
	}
	for status, want := range map[int]error{
		http.StatusPaymentRequired: steel.ErrCredit, http.StatusTooManyRequests: steel.ErrBusy, http.StatusUnprocessableEntity: steel.ErrProfile,
	} {
		server.Refuse(status)
		if _, err := client.Create(ctx, steeltest.Key, steel.Options{Timeout: time.Hour}); !errors.Is(err, want) {
			t.Fatalf("HTTP %d: %v", status, err)
		}
	}
	if err := errors.Join(client.Release(ctx, steeltest.Key, "gone"), client.DeleteProfile(ctx, steeltest.Key, "gone")); err != nil {
		t.Fatal("what is already gone needs no cleanup", err)
	}
}
