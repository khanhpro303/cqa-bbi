package dropship

import (
	"context"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// A source can accept a booking that the carrier then refuses (Goship's
// carrier_error). CQA abandons that attempt: it records the attempt's code on
// the shipment, cancels it at the source (catalog: cancel) and lets the
// order be booked again. Callbacks about a recorded attempt are ignored, and
// a retry waits until every abandoned attempt is cancelled, so one order
// never has two live bookings.

// abandonedBooking is the error a booking call returns for such an attempt.
type abandonedBooking struct {
	Code   string
	Reason string
}

func (e *abandonedBooking) Error() string { return errCarrierRejected.Error() + ": " + e.Reason }
func (e *abandonedBooking) Unwrap() error { return errCarrierRejected }

const (
	// detailAbandoned lists, space separated, the codes of attempts CQA
	// abandoned. detailCancelPending lists those not yet cancelled at the
	// source. Internal: views drop "_" keys.
	detailAbandoned     = "_abandoned"
	detailCancelPending = "_cancel_pending"
	// detailRejection is the carrier's reason for the last refused booking.
	detailRejection = "rejection_reason"
	// detailCancelFailed lists attempts the source refused to cancel: staff
	// check them at the source. They no longer hold a retry.
	detailCancelFailed = "cancel_failed"
)

var errCancelPending = &Fault{409, "booking_cancel_pending"}

func detailCodes(row models.DropshipShipment, key string) []string {
	listed, _ := decodeDetails(row.Details)[key].(string)
	return strings.Fields(listed)
}

func abandonedCodes(row models.DropshipShipment) []string { return detailCodes(row, detailAbandoned) }

func abandonedCode(row models.DropshipShipment, code string) bool {
	return code != "" && slices.Contains(abandonedCodes(row), code)
}

// withCode is a code list with one more code. A bounded list keeps the
// newest codes that fit in codeListBudget bytes (shipment details clip
// longer text); an unbounded one keeps all (a list that holds a retry is
// one code long by construction: a retry waits until it is empty).
func withCode(codes []string, code string, bounded bool) string {
	if code != "" && len(code) <= 100 && !strings.ContainsAny(code, " \t\r\n") && !slices.Contains(codes, code) {
		codes = append(codes, code)
	}
	if bounded {
		size, from := 0, len(codes)
		for from > 0 && size+len(codes[from-1])+1 <= codeListBudget {
			from--
			size += len(codes[from]) + 1
		}
		codes = codes[from:]
	}
	return strings.Join(codes, " ")
}

const codeListBudget = 400

// rejectionReason is what the carrier said, without CQA's own wording.
func rejectionReason(err error) string {
	var abandoned *abandonedBooking
	if errors.As(err, &abandoned) {
		return abandoned.Reason
	}
	if err == nil || err.Error() == errCarrierRejected.Error() {
		return ""
	}
	return clip(strings.TrimPrefix(err.Error(), errCarrierRejected.Error()+": "), 300)
}

// cancelAbandoned cancels the shipment's pending attempts at the source. An
// attempt whose cancel may still pass (server or network failure) stays
// pending and holds a retry; one the source refuses, or that CQA cannot
// reach any more, goes to staff (detailCancelFailed) and holds nothing.
func (s *Service) cancelAbandoned(ctx context.Context, row models.DropshipShipment) error {
	pending := detailCodes(row, detailCancelPending)
	if len(pending) == 0 {
		return nil
	}
	profile, _ := sourceProfile(row.Provider)
	if profile.cancel == nil {
		return errCancelPending
	}
	// Without a usable connection nothing is known about the attempt: it
	// keeps holding a retry until the connection works again.
	var connection models.DropshipConnection
	if err := s.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", row.ConnectionID, row.TenantID).Take(&connection).Error; err != nil {
		return errCancelPending
	}
	token, err := s.carrierToken(connection)
	if err != nil {
		return errCancelPending
	}
	left, failed := []string{}, detailCodes(row, detailCancelFailed)
	for _, code := range pending {
		switch err := profile.cancel(ctx, s.Client, carrierBase(connection), token, code); {
		case err == nil:
		case finalCancelFailure(err):
			failed = append(failed, code)
		default:
			left = append(left, code)
		}
	}
	if len(failed) != len(detailCodes(row, detailCancelFailed)) {
		log.Printf("[dropship] the source would not cancel an abandoned %s booking of shipment %s; staff must check it", row.Provider, row.ID)
	}
	if len(left) != len(pending) {
		details, _ := mergeDetails(row.Details, map[string]any{
			detailCancelPending: strings.Join(left, " "), detailCancelFailed: withCode(failed, "", true),
		})
		if err := s.DB.WithContext(ctx).Model(&models.DropshipShipment{}).Where("id = ?", row.ID).
			UpdateColumn("details", details).Error; err != nil {
			return err
		}
	}
	if len(left) != 0 {
		return errCancelPending
	}
	return nil
}

// finalCancelFailure: the source looked at the request and refused it (a
// 4xx other than sign-in, timeout or rate limit). Trying again would not
// change the answer; a new token or a quiet moment might change the others.
func finalCancelFailure(err error) bool {
	var failure *carrierHTTPError
	if !errors.As(err, &failure) || failure.Status < 400 || failure.Status >= 500 {
		return false
	}
	switch failure.Status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusRequestTimeout, http.StatusTooManyRequests:
		return false
	}
	return true
}

// settleAbandoned runs before a booking is sent again: an earlier attempt of
// the same order that is still live at the source is cancelled first.
func (s *Service) settleAbandoned(ctx context.Context, tenant string, input Input) error {
	var row models.DropshipShipment
	err := s.DB.WithContext(ctx).Where("tenant_id = ? AND state = ? AND ((sandbox = ? AND order_reference = ?) OR request_id = ?)",
		tenant, "rejected", *input.Sandbox, input.OrderReference, input.RequestID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	cancelCtx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	return s.cancelAbandoned(cancelCtx, row)
}
