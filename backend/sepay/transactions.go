package sepay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/jobevents"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/realtime"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// EventTransaction is the job event fired for each stored transaction.
const EventTransaction = "sepay.transaction"

// Transaction statuses.
const (
	StatusReceived  = "received"
	StatusProcessed = "processed"
)

// MaxBodyBytes caps the webhook body; a SePay payload is well under 2 KB.
const MaxBodyBytes = 64 << 10

var errSePayTransactionDeleted = errors.New("sepay transaction permanently deleted")

var vietnam = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Ho_Chi_Minh")
	if err != nil {
		return time.FixedZone("ICT", 7*3600)
	}
	return loc
}()

// Vietnam is Asia/Ho_Chi_Minh, the zone of SePay's transactionDate.
func Vietnam() *time.Location { return vietnam }

// ErrBadPayload is returned for a body that is not a SePay transaction.
var ErrBadPayload = errors.New("nội dung webhook không đúng định dạng SePay")

// flexInt reads a JSON number or a numeric string; null and "" read as 0.
type flexInt int64

func (f *flexInt) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*f = 0
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			*f = 0
			return nil
		}
		b = []byte(s)
	}
	n, err := strconv.ParseInt(string(b), 10, 64)
	if err != nil {
		// Some senders write 5000000.0
		fl, ferr := strconv.ParseFloat(string(b), 64)
		if ferr != nil {
			return err
		}
		n = int64(fl)
	}
	*f = flexInt(n)
	return nil
}

// flexString reads a JSON string; null reads as "" and numbers as their text.
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*f = ""
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*f = flexString(s)
		return nil
	}
	*f = flexString(b)
	return nil
}

// Payload is SePay's webhook body.
type Payload struct {
	ID              flexInt    `json:"id"`
	Gateway         flexString `json:"gateway"`
	TransactionDate flexString `json:"transactionDate"`
	AccountNumber   flexString `json:"accountNumber"`
	SubAccount      flexString `json:"subAccount"`
	Code            flexString `json:"code"`
	Content         flexString `json:"content"`
	TransferType    flexString `json:"transferType"`
	Description     flexString `json:"description"`
	TransferAmount  flexInt    `json:"transferAmount"`
	Accumulated     flexInt    `json:"accumulated"`
	ReferenceCode   flexString `json:"referenceCode"`
}

// ParsePayload decodes and checks a JSON webhook body.
func ParsePayload(raw []byte) (Payload, error) {
	var p Payload
	if err := json.Unmarshal(raw, &p); err != nil {
		return p, ErrBadPayload
	}
	if p.ID <= 0 || p.TransferAmount < 0 {
		return p, ErrBadPayload
	}
	switch strings.ToLower(strings.TrimSpace(string(p.TransferType))) {
	case "in", "out":
	default:
		return p, ErrBadPayload
	}
	return p, nil
}

func clipText(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// Transaction turns the payload into a row (not yet stored).
func (p Payload) Transaction(tenantID string, raw []byte, now time.Time) models.SePayTransaction {
	date, err := time.ParseInLocation("2006-01-02 15:04:05", strings.TrimSpace(string(p.TransactionDate)), vietnam)
	if err != nil {
		date = now
	}
	return models.SePayTransaction{
		ID:              pkg.NewUUID(),
		TenantID:        tenantID,
		SePayID:         int64(p.ID),
		Gateway:         clipText(string(p.Gateway), 100),
		TransactionDate: date.UTC(),
		AccountNumber:   clipText(string(p.AccountNumber), 50),
		SubAccount:      clipText(string(p.SubAccount), 100),
		Code:            clipText(string(p.Code), 100),
		Content:         clipText(string(p.Content), 2000),
		Description:     clipText(string(p.Description), 2000),
		TransferType:    strings.ToLower(strings.TrimSpace(string(p.TransferType))),
		TransferAmount:  int64(p.TransferAmount),
		Accumulated:     int64(p.Accumulated),
		ReferenceCode:   clipText(string(p.ReferenceCode), 100),
		RawPayload:      string(raw),
		Status:          StatusReceived,
		CreatedAt:       now,
	}
}

// Store inserts a transaction once and returns the existing row on retry.
// For a deleted transaction, it returns the incoming row marked processed
// without persisting it, so the webhook acknowledges it without notifying.
func Store(ctx context.Context, database *gorm.DB, row models.SePayTransaction) (stored models.SePayTransaction, inserted bool, err error) {
	// The row contains bank details and the raw webhook body. Keep SQL traces out of application logs.
	query := database.WithContext(ctx).Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})
	var deleted int64
	if err := query.Model(&models.SePayTransactionDeletion{}).
		Where("tenant_id = ? AND sepay_id = ?", row.TenantID, row.SePayID).
		Count(&deleted).Error; err != nil {
		return row, false, err
	}
	if deleted > 0 {
		row.Status = StatusProcessed
		return row, false, nil
	}
	err = query.Transaction(func(tx *gorm.DB) error {
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
		if res.Error != nil {
			return res.Error
		}

		// Use a locking read after the insert. If an owner deletion committed
		// while the insert was waiting, returning the sentinel rolls this insert
		// back before the webhook handler can publish it.
		var tombstone models.SePayTransactionDeletion
		tombstoneResult := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id").Where("tenant_id = ? AND sepay_id = ?", row.TenantID, row.SePayID).
			First(&tombstone)
		if tombstoneResult.Error == nil {
			return errSePayTransactionDeleted
		}
		if !errors.Is(tombstoneResult.Error, gorm.ErrRecordNotFound) {
			return tombstoneResult.Error
		}
		if res.RowsAffected == 1 {
			stored = row
			inserted = true
			return nil
		}
		stored = models.SePayTransaction{}
		return tx.Where("tenant_id = ? AND sepay_id = ?", row.TenantID, row.SePayID).First(&stored).Error
	})
	if errors.Is(err, errSePayTransactionDeleted) {
		row.Status = StatusProcessed
		return row, false, nil
	}
	if err != nil {
		return row, false, err
	}
	return stored, inserted, nil
}

// Processor fires stored transactions at the notification jobs.
type Processor struct {
	DB         *gorm.DB
	Dispatcher *jobevents.Dispatcher
	Now        func() time.Time
}

// NewProcessor uses the real job dispatcher.
func NewProcessor(database *gorm.DB) *Processor {
	return &Processor{DB: database, Dispatcher: jobevents.NewDispatcher(database), Now: time.Now}
}

// Event wraps a stored transaction as a job event.
func Event(tx models.SePayTransaction) jobevents.Event {
	return jobevents.Event{TenantID: tx.TenantID, Type: EventTransaction, Key: strconv.FormatInt(tx.SePayID, 10), Data: tx}
}

// Process notifies the jobs about one stored transaction and marks it
// processed. Running it twice is safe: each job gets each transaction once.
func (p *Processor) Process(ctx context.Context, tx models.SePayTransaction) error {
	if tx.Status == StatusProcessed {
		return nil
	}
	p.suggestCustomer(ctx, tx)
	if _, err := p.Dispatcher.Fire(ctx, Event(tx)); err != nil {
		return err
	}
	now := p.Now()
	return p.DB.WithContext(ctx).Model(&models.SePayTransaction{}).
		Where("id = ? AND status = ?", tx.ID, StatusReceived).
		Updates(map[string]any{"status": StatusProcessed, "processed_at": now}).Error
}

// Redrive processes transactions left "received" (the process stopped after
// storing them, or a database error interrupted the notice).
func (p *Processor) Redrive(ctx context.Context, olderThan time.Duration, limit int) (int, error) {
	var rows []models.SePayTransaction
	cutoff := p.Now().Add(-olderThan)
	if err := p.DB.WithContext(ctx).Where("status = ? AND created_at < ?", StatusReceived, cutoff).
		Order("created_at").Limit(limit).Find(&rows).Error; err != nil {
		return 0, err
	}
	done := 0
	for _, row := range rows {
		if err := p.Process(ctx, row); err != nil {
			log.Printf("[sepay] redrive transaction %d of tenant %s: %v", row.SePayID, row.TenantID, err)
			continue
		}
		done++
	}
	return done, nil
}

// RunRedrive re-drives stuck transactions, and staff replies whose reading was
// cut off, every minute until ctx ends.
func (p *Processor) RunRedrive(ctx context.Context, cfg *config.Config) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := p.Redrive(ctx, time.Minute, 50); err != nil {
				log.Printf("[sepay] redrive: %v", err)
			}
			if err := ResumeReplies(ctx, p.DB, cfg); err != nil {
				log.Printf("[sepay] resume staff replies: %v", err)
			}
		}
	}
}

// LoadEvent rebuilds the event of a transaction key, for a manual resend.
func LoadEvent(ctx context.Context, database *gorm.DB, tenantID, key string) (jobevents.Event, error) {
	id, err := strconv.ParseInt(key, 10, 64)
	if err != nil {
		return jobevents.Event{}, fmt.Errorf("mã giao dịch không hợp lệ")
	}
	var tx models.SePayTransaction
	if err := database.WithContext(ctx).Where("tenant_id = ? AND sepay_id = ?", tenantID, id).First(&tx).Error; err != nil {
		return jobevents.Event{}, err
	}
	return Event(tx), nil
}

// PublishReceived tells open job pages that a transaction arrived.
func PublishReceived(ctx context.Context, tenantID string) {
	realtime.Publish(ctx, tenantID, realtime.EventJobEventsUpdated)
}

// MaskAccount shows only the last 4 digits of an account number.
func MaskAccount(number string) string {
	number = strings.TrimSpace(number)
	r := []rune(number)
	if len(r) <= 4 {
		return number
	}
	return "••" + string(r[len(r)-4:])
}
