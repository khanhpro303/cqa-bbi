package dropship

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// Webhooks are how shipments reach CQA, and a webhook can be lost. Sources
// that list their shipments by creation time are read back on a schedule
// (and on demand, the "sync_shipments" action): every shipment goes through
// the same intake as its webhook, so one CQA missed arrives, and one it has
// is brought up to date.

// ActionSyncShipments reads the source's recent shipments into CQA.
const ActionSyncShipments = "sync_shipments"

const (
	// syncWindow is how far back the scheduled read goes; syncManualWindow
	// the action's.
	syncWindow       = 72 * time.Hour
	syncManualWindow = 7 * 24 * time.Hour
	syncEvery        = 30 * time.Minute
	syncPageSize     = 100
	// syncMaxPages bounds one read (syncMaxPages × syncPageSize shipments).
	syncMaxPages = 20
)

// SyncResult counts what one read did.
type SyncResult struct {
	Read   int `json:"read"`
	Added  int `json:"added"`
	Failed int `json:"failed"`
}

// goshipRecent lists the account's shipments created in [from, to], one
// page at a time (GET /shipments/search?from=&to=, paged like the shipment
// listing); more is true while pages remain.
func goshipRecent(ctx context.Context, client *http.Client, base, token string, from, to time.Time, page int) ([]CarrierOrder, bool, error) {
	var reply struct {
		Data []goshipShipment `json:"data"`
		Meta struct {
			Pagination struct {
				TotalPages flexNumber `json:"total_pages"`
			} `json:"pagination"`
		} `json:"meta"`
	}
	query := url.Values{
		"from": {strconv.FormatInt(from.Unix(), 10)}, "to": {strconv.FormatInt(to.Unix(), 10)},
		"size": {strconv.Itoa(syncPageSize)}, "page": {strconv.Itoa(page)},
	}
	if err := carrierJSON(ctx, client, http.MethodGet, base+"/shipments/search?"+query.Encode(), goshipHeaders(token), nil, &reply); err != nil {
		return nil, false, err
	}
	orders := make([]CarrierOrder, 0, len(reply.Data))
	for _, item := range reply.Data {
		if order, err := item.order(); err == nil {
			orders = append(orders, order)
		}
	}
	more := len(reply.Data) >= syncPageSize
	if total := reply.Meta.Pagination.TotalPages; total.Set && total.Value > 0 {
		more = float64(page) < total.Value
	}
	return orders, more, nil
}

// SyncShipments reads the connection's shipments created since `since`
// through the webhook intake.
func (s *Service) SyncShipments(ctx context.Context, connection models.DropshipConnection, since time.Time) (SyncResult, error) {
	var result SyncResult
	profile, ok := sourceProfile(connection.Provider)
	if !ok || profile.recent == nil {
		return result, errActionUnsupported
	}
	token, err := s.carrierToken(connection)
	if err != nil {
		return result, errConnect
	}
	base, now := carrierBase(connection), time.Now()
	for page := 1; page <= syncMaxPages; page++ {
		orders, more, err := profile.recent(ctx, s.Client, base, token, since, now, page)
		if err != nil {
			return result, sourceReadError{err}
		}
		for _, order := range orders {
			result.Read++
			var known int64
			if err := s.DB.WithContext(ctx).Model(&models.DropshipShipment{}).
				Where("connection_id = ? AND carrier_code = ?", connection.ID, order.Code).Count(&known).Error; err != nil {
				return result, err
			}
			row, err := s.syncCarrier(ctx, carrierHint(connection), order, false, &connection)
			switch {
			case err != nil:
				result.Failed++
			case known == 0 && row.ID != "":
				result.Added++
			}
		}
		if !more {
			break
		}
	}
	return result, nil
}

// RunCarrierSync reads every enabled connection's recent shipments on a
// schedule, so a lost webhook is caught within syncEvery.
func (s *Service) RunCarrierSync(ctx context.Context) {
	timer := time.NewTimer(2 * time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		s.syncAll(ctx)
		timer.Reset(syncEvery)
	}
}

func (s *Service) syncAll(ctx context.Context) {
	var providers []string
	for _, profile := range sourceCatalog {
		if profile.recent != nil {
			providers = append(providers, profile.Key)
		}
	}
	if len(providers) == 0 {
		return
	}
	var connections []models.DropshipConnection
	if err := s.DB.WithContext(ctx).Where("provider IN ? AND enabled = ?", providers, true).Find(&connections).Error; err != nil {
		log.Print("[dropship] scheduled sync could not list connections")
		return
	}
	for _, connection := range connections {
		if len(connection.Token) == 0 {
			continue
		}
		syncCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		result, err := s.SyncShipments(syncCtx, connection, time.Now().Add(-syncWindow))
		cancel()
		switch {
		case err != nil && !errors.Is(err, context.Canceled):
			log.Printf("[dropship] tenant=%s %s sync failed: %v", connection.TenantID, connection.Provider, err)
		case result.Added > 0:
			log.Printf("[dropship] tenant=%s %s sync added %d shipments a webhook missed", connection.TenantID, connection.Provider, result.Added)
		}
	}
}

// sourceReadError marks a failed call to the source (not to CQA's database),
// so the action can name the cause the way the other actions do.
type sourceReadError struct{ err error }

func (e sourceReadError) Error() string { return e.err.Error() }
func (e sourceReadError) Unwrap() error { return e.err }

// syncAction runs ActionSyncShipments for RunConnectionAction.
func (s *Service) syncAction(ctx context.Context, profile SourceProfile, connection models.DropshipConnection, result ActionResult, fault func(error) error) (ActionResult, error) {
	synced, err := s.SyncShipments(ctx, connection, time.Now().Add(-syncManualWindow))
	if read := (sourceReadError{}); errors.As(err, &read) {
		return result, fault(read.err)
	}
	if err != nil {
		return result, err
	}
	result.OK = true
	result.Message = fmt.Sprintf("Đã đọc %d vận đơn tạo trong 7 ngày qua trên %s, thêm %d vận đơn CQA chưa có.", synced.Read, profile.Name, synced.Added)
	if synced.Failed > 0 {
		result.Message += fmt.Sprintf(" %d vận đơn chưa đọc được, CQA sẽ thử lại ở lần đồng bộ sau.", synced.Failed)
	}
	return result, nil
}
