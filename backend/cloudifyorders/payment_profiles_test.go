package cloudifyorders

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPaymentProfilesPreserveLegacyReceiptAndUseExplicitSelection(t *testing.T) {
	legacyValues := map[string]string{
		KeyPaymentBankBIN: "970415", KeyPaymentAccountNo: "00123456789", KeyPaymentAccountName: "Công ty mẫu",
	}
	legacy := ParseSettings(legacyValues)
	got := legacy.PaymentProfileConfig
	if len(got.Profiles) != 1 || got.ReceiptProfileID != legacyReceiptPaymentProfile ||
		got.Profiles[0].ID != legacyReceiptPaymentProfile || got.Profiles[0].Description == "" ||
		legacy.PaymentAccount.AccountNo != "00123456789" {
		t.Fatalf("legacy receipt account did not migrate: %+v", got)
	}
	legacyValues[KeyNotifyEnabled] = "true"
	if ParseSettings(legacyValues).PaymentProfilesRevision != legacy.PaymentProfilesRevision {
		t.Fatal("unrelated settings changed the payment revision")
	}
	shipping := PaymentProfile{
		ID: "ship", Name: "Phí vận chuyển", Description: "Dùng để thu phí ship bổ sung.",
		PaymentAccount: PaymentAccount{BankBIN: "970436", AccountNo: "EGO1234567", AccountName: "Công ty kho"},
	}
	profiles := append(got.Profiles, shipping)
	for _, receiptID := range []string{shipping.ID, ""} {
		config, err := NewPaymentProfileConfig(profiles, receiptID, "")
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(config)
		if err != nil {
			t.Fatal(err)
		}
		legacyValues[KeyPaymentProfiles] = string(encoded)
		settings := ParseSettings(legacyValues)
		wantAccount := shipping.PaymentAccount
		if receiptID == "" {
			wantAccount = PaymentAccount{}
		}
		if len(settings.PaymentProfileConfig.Profiles) != 2 || settings.PaymentAccount != wantAccount ||
			settings.PaymentProfilesRevision == legacy.PaymentProfilesRevision {
			t.Fatalf("saved selection did not supersede legacy settings: %+v", settings.PaymentProfileConfig)
		}
	}
	legacyValues[KeyPaymentProfiles] = `{"profiles":[],"receiptProfileId":""}`
	if empty := ParseSettings(legacyValues); len(empty.PaymentProfileConfig.Profiles) != 0 || !empty.PaymentAccount.IsEmpty() {
		t.Fatal("clearing all profiles brought back the legacy receipt account")
	}
}

func TestNewPaymentProfileConfigValidation(t *testing.T) {
	valid := PaymentProfile{
		ID: " phiship ", Name: " Phí vận chuyển ", Description: " Thu thêm phí ship. ",
		PaymentAccount: PaymentAccount{BankBIN: " 970436 ", AccountNo: " 00123456789 ", AccountName: " Công ty kho "},
	}
	config, err := NewPaymentProfileConfig([]PaymentProfile{valid}, " phiship ", "")
	if err != nil || config.Profiles[0].Name != "Phí vận chuyển" || config.Profiles[0].Description != "Thu thêm phí ship." ||
		config.ReceiptAccount().AccountNo != "00123456789" {
		t.Fatalf("normalize profile: %+v, %v", config, err)
	}
	missingContext, invalidAccount, longName := valid, valid, valid
	missingContext.Description = "  "
	invalidAccount.AccountNo = "abc/123"
	longName.Name = strings.Repeat("ễ", MaxPaymentProfileName+1)
	for _, tt := range []struct {
		name, receipt string
		profiles      []PaymentProfile
	}{
		{name: "duplicate ID", profiles: []PaymentProfile{valid, valid}},
		{name: "missing context", profiles: []PaymentProfile{missingContext}},
		{name: "invalid account", profiles: []PaymentProfile{invalidAccount}},
		{name: "long Unicode name", profiles: []PaymentProfile{longName}},
		{name: "unknown receipt selection", profiles: []PaymentProfile{valid}, receipt: "unknown"},
		{name: "profile limit", profiles: make([]PaymentProfile, MaxPaymentProfiles+1)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := NewPaymentProfileConfig(tt.profiles, tt.receipt, ""); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}
