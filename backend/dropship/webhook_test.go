package dropship

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestViettelWebhookRejectsMissingOrWrongSecretBeforeLookingUpShipment(t *testing.T) {
	fixture := uuid.NewString()
	service := New(nil, "01234567890123456789012345678901")
	encrypted, err := pkg.Encrypt([]byte(fixture), service.Key)
	if err != nil {
		t.Fatal(err)
	}
	connection := models.DropshipConnection{WebhookSecret: encrypted}
	for _, test := range []struct{ header, body string }{
		{"", `{"TOKEN":"` + fixture + `","DATA":{"ORDER_REFERENCE":"other"}}`},
		{"provider-auth", `{"TOKEN":"different","DATA":{"ORDER_REFERENCE":"other"}}`},
	} {
		err := service.viettelWebhook(t.Context(), connection, "application/json", test.header, []byte(test.body))
		var fault *Fault
		if !errors.As(err, &fault) || fault.Status != 401 {
			t.Fatalf("viettelWebhook() error = %v, want 401", err)
		}
	}
}
