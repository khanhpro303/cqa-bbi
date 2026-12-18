package cloudifyorders

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	MaxPaymentProfiles          = 20
	MaxPaymentProfileName       = 80
	MaxPaymentProfileContext    = 240
	legacyReceiptPaymentProfile = "legacy-receipt"
)

var paymentProfileID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// PaymentProfile pairs a bank account with the business context in which it should be used.
type PaymentProfile struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	PaymentAccount
}

// PaymentProfileConfig is one atomic tenant setting. Each purpose names the
// profile it uses: an empty receipt ID uses the text template; an empty
// dropship ID collects dropship fees on the receipt account, as before the
// purpose existed.
type PaymentProfileConfig struct {
	Profiles         []PaymentProfile `json:"profiles"`
	ReceiptProfileID string           `json:"receiptProfileId"`
	// DropshipProfileID is the account customers pay back the shipping fee
	// the shop paid a carrier for them (Vận chuyển › dropship).
	DropshipProfileID string `json:"dropshipProfileId,omitempty"`
}

// NewPaymentProfileConfig trims and validates a complete payment configuration.
func NewPaymentProfileConfig(profiles []PaymentProfile, receiptProfileID, dropshipProfileID string) (PaymentProfileConfig, error) {
	if len(profiles) > MaxPaymentProfiles {
		return PaymentProfileConfig{}, fmt.Errorf("chỉ được cấu hình tối đa %d mã VietQR", MaxPaymentProfiles)
	}
	config := PaymentProfileConfig{
		Profiles:          make([]PaymentProfile, 0, len(profiles)),
		ReceiptProfileID:  strings.TrimSpace(receiptProfileID),
		DropshipProfileID: strings.TrimSpace(dropshipProfileID),
	}
	seen := make(map[string]bool, len(profiles))
	for i, profile := range profiles {
		profile.ID = strings.TrimSpace(profile.ID)
		profile.Name = strings.TrimSpace(profile.Name)
		profile.Description = strings.TrimSpace(profile.Description)
		profile.PaymentAccount = profile.PaymentAccount.trimmed()
		if !paymentProfileID.MatchString(profile.ID) || seen[profile.ID] {
			return PaymentProfileConfig{}, fmt.Errorf("định danh của mã VietQR số %d không hợp lệ hoặc bị trùng", i+1)
		}
		if profile.Name == "" || utf8.RuneCountInString(profile.Name) > MaxPaymentProfileName {
			return PaymentProfileConfig{}, fmt.Errorf("tên mã VietQR số %d phải có từ 1 đến %d ký tự", i+1, MaxPaymentProfileName)
		}
		if profile.Description == "" || utf8.RuneCountInString(profile.Description) > MaxPaymentProfileContext {
			return PaymentProfileConfig{}, fmt.Errorf("mô tả của mã VietQR số %d phải có từ 1 đến %d ký tự", i+1, MaxPaymentProfileContext)
		}
		if err := profile.PaymentAccount.Validate(); err != nil {
			return PaymentProfileConfig{}, fmt.Errorf("mã VietQR số %d: %w", i+1, err)
		}
		seen[profile.ID] = true
		config.Profiles = append(config.Profiles, profile)
	}
	if config.ReceiptProfileID != "" && !seen[config.ReceiptProfileID] {
		return PaymentProfileConfig{}, errors.New("mã VietQR cho phiếu xác nhận phải nằm trong danh sách đã cấu hình")
	}
	if config.DropshipProfileID != "" && !seen[config.DropshipProfileID] {
		return PaymentProfileConfig{}, errors.New("mã VietQR thu phí giao hàng chi hộ phải nằm trong danh sách đã cấu hình")
	}
	return config, nil
}

// ReceiptAccount projects the selected profile into the existing receipt delivery flow.
func (config PaymentProfileConfig) ReceiptAccount() PaymentAccount {
	return config.profileAccount(config.ReceiptProfileID)
}

// DropshipAccount is the account dropship fees are collected on: the
// dropship profile, else the receipt account.
func (config PaymentProfileConfig) DropshipAccount() PaymentAccount {
	if config.DropshipProfileID != "" {
		return config.profileAccount(config.DropshipProfileID)
	}
	return config.ReceiptAccount()
}

func (config PaymentProfileConfig) profileAccount(id string) PaymentAccount {
	if id != "" {
		for _, profile := range config.Profiles {
			if profile.ID == id {
				return profile.PaymentAccount
			}
		}
	}
	return PaymentAccount{}
}

func parsePaymentProfiles(values map[string]string) (PaymentProfileConfig, string) {
	config := PaymentProfileConfig{Profiles: []PaymentProfile{}}
	raw := values[KeyPaymentProfiles]
	if raw != "" {
		var saved PaymentProfileConfig
		if json.Unmarshal([]byte(raw), &saved) == nil && saved.Profiles != nil {
			config = saved
		}
	} else {
		account := PaymentAccount{
			BankBIN:     values[KeyPaymentBankBIN],
			AccountNo:   values[KeyPaymentAccountNo],
			AccountName: values[KeyPaymentAccountName],
		}.trimmed()
		if !account.IsEmpty() {
			config.Profiles = append(config.Profiles, PaymentProfile{
				ID:             legacyReceiptPaymentProfile,
				Name:           "Thanh toán đơn hàng",
				Description:    "Tài khoản nhận tiền đơn hàng trên phiếu xác nhận Cloudify.",
				PaymentAccount: account,
			})
			config.ReceiptProfileID = legacyReceiptPaymentProfile
		}
		// Legacy settings have no collection row. Hash their effective configuration
		// so an edit opened before another legacy or modern write can be detected.
		encoded, _ := json.Marshal(config)
		raw = string(encoded)
	}
	digest := sha256.Sum256([]byte(raw))
	return config, hex.EncodeToString(digest[:])
}
