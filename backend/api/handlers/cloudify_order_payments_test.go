package handlers

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestCloudifyPaymentProfilesRevisionMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}, &models.CloudifyOrderWatch{}, &models.CloudifyOrderEvent{}, &models.ActivityLog{}); err != nil {
		t.Fatal(err)
	}
	const tenant = "cloudify-payments"
	legacy := cloudifyorders.PaymentAccount{BankBIN: "970415", AccountNo: "00123456789", AccountName: "Công ty mẫu"}
	w, result := agentsTestRequest(t, SaveCloudifyOrderWatch, http.MethodPut, "", tenant, "owner", cloudifyOrderSettingsBody{
		PaymentBankBIN: &legacy.BankBIN, PaymentAccountNo: &legacy.AccountNo, PaymentAccountName: &legacy.AccountName,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("save legacy account: %d %s", w.Code, w.Body.String())
	}
	settings := result["settings"].(map[string]any)
	legacyID, _ := settings["receipt_payment_profile_id"].(string)
	revision, _ := settings["payment_profiles_revision"].(string)
	if legacyID == "" || len(revision) != 64 {
		t.Fatalf("legacy payment is not represented in the profile API: %v", settings)
	}

	receipt := cloudifyorders.PaymentProfile{
		ID: legacyID, Name: "Tiền hàng", Description: "Dùng trên phiếu xác nhận.", PaymentAccount: legacy,
	}
	shipping := cloudifyorders.PaymentProfile{
		ID: "shipping", Name: "Phí ship", Description: "Dùng khi thu phí ship bổ sung.",
		PaymentAccount: cloudifyorders.PaymentAccount{BankBIN: "970422", AccountNo: "123456789", AccountName: "Công ty vận chuyển"},
	}
	results := make(chan error, 2)
	for _, selected := range []string{legacyID, shipping.ID} {
		values := map[string]string{}
		body := cloudifyOrderSettingsBody{
			PaymentProfiles: []cloudifyorders.PaymentProfile{receipt, shipping}, ReceiptPaymentProfileID: &selected, PaymentProfilesRevision: &revision,
		}
		if err := applyCloudifyPaymentProfileSettings(body, values); err != nil {
			t.Fatal(err)
		}
		go func() { results <- saveCloudifyWatchSettings(t.Context(), tenant, values, &revision) }()
	}
	var saved, conflicted int
	for range 2 {
		switch err := <-results; {
		case err == nil:
			saved++
		case errors.Is(err, errCloudifyPaymentProfilesConflict):
			conflicted++
		default:
			t.Fatal(err)
		}
	}
	if saved != 1 || conflicted != 1 {
		t.Fatalf("expected exactly one save and one conflict, got %d saves and %d conflicts", saved, conflicted)
	}
	current, err := cloudifyorders.LoadSettings(database, tenant)
	if err != nil || len(current.PaymentProfileConfig.Profiles) != 2 || current.PaymentProfilesRevision == revision {
		t.Fatalf("load saved profiles: %+v %v", current.PaymentProfileConfig, err)
	}

	// A stale mixed update must leave both the receipt and watch settings intact.
	poll := 45
	none := ""
	w, _ = agentsTestRequest(t, SaveCloudifyOrderWatch, http.MethodPut, "", tenant, "owner", cloudifyOrderSettingsBody{
		PollSeconds: &poll, PaymentProfiles: []cloudifyorders.PaymentProfile{}, ReceiptPaymentProfileID: &none, PaymentProfilesRevision: &revision,
	})
	if w.Code != http.StatusConflict {
		t.Fatalf("stale revision: %d %s", w.Code, w.Body.String())
	}
	afterConflict, err := cloudifyorders.LoadSettings(database, tenant)
	if err != nil || afterConflict.PaymentProfilesRevision != current.PaymentProfilesRevision || afterConflict.PollInterval != current.PollInterval {
		t.Fatalf("stale request changed settings: %+v %v", afterConflict.PaymentProfileConfig, err)
	}

	w, _ = agentsTestRequest(t, SaveCloudifyOrderWatch, http.MethodPut, "", tenant, "owner", cloudifyOrderSettingsBody{PollSeconds: &poll})
	if w.Code != http.StatusOK {
		t.Fatalf("save unrelated settings: %d %s", w.Code, w.Body.String())
	}
	w, result = agentsTestRequest(t, SaveCloudifyOrderWatch, http.MethodPut, "", tenant, "owner", cloudifyOrderSettingsBody{
		PaymentProfiles: []cloudifyorders.PaymentProfile{receipt, shipping}, ReceiptPaymentProfileID: &none, PaymentProfilesRevision: &current.PaymentProfilesRevision,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("switch to text receipts: %d %s", w.Code, w.Body.String())
	}
	settings = result["settings"].(map[string]any)
	if settings["payment_account_no"] != "" || settings["receipt_payment_profile_id"] != "" ||
		len(settings["payment_profiles"].([]any)) != 2 || settings["poll_seconds"] != float64(poll) {
		t.Fatalf("text mode must retain profiles and unrelated settings: %v", settings)
	}
}

func TestCloudifyVietQRPreviewRejectsInvalidDraft(t *testing.T) {
	input := cloudifyorders.VietQRPreviewInput{
		PaymentAccount: cloudifyorders.PaymentAccount{BankBIN: "970415", AccountNo: "invalid/account", AccountName: "Công ty mẫu"},
	}
	w, result := agentsTestRequest(t, PreviewCloudifyVietQR, http.MethodPost, "", "tenant-preview", "owner", input)
	if w.Code != http.StatusBadRequest || result["error"] == nil || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("invalid preview: %d %s", w.Code, w.Body.String())
	}
}
