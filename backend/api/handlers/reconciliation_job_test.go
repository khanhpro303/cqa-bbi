package handlers

import (
	"net/http"
	"testing"

	"github.com/vietbui/chat-quality-agent/reconciliationjob"
)

func TestPersonalScheduledResultNeverRetriesAmbiguousSends(t *testing.T) {
	cases := []struct {
		status int
		code   string
		want   string
	}{
		{http.StatusOK, "", reconciliationjob.OutcomeSent},
		{http.StatusAccepted, "", reconciliationjob.OutcomeUnconfirmed},
		{http.StatusUnprocessableEntity, "scheduled_delivery_unknown", reconciliationjob.OutcomeUnconfirmed},
		{http.StatusConflict, "delivery_id_conflict", reconciliationjob.OutcomeUnconfirmed},
		{http.StatusBadGateway, "", reconciliationjob.OutcomeUnconfirmed},
		{http.StatusConflict, "group_unavailable", reconciliationjob.OutcomeFailed},
		{http.StatusConflict, "account_binding_mismatch", reconciliationjob.OutcomeFailed},
		{http.StatusServiceUnavailable, "account_not_connected", reconciliationjob.OutcomeFailed},
		{http.StatusBadRequest, "invalid_scheduled_reconciliation", reconciliationjob.OutcomeFailed},
	}
	for _, c := range cases {
		got := personalScheduledResult(c.status, c.code)
		if got.Outcome != c.want || (got.Outcome != reconciliationjob.OutcomeSent && got.Reason == "") {
			t.Errorf("%d %s: got %+v, want %s", c.status, c.code, got, c.want)
		}
	}
}
