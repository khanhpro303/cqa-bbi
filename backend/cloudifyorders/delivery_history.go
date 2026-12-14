package cloudifyorders

import (
	"encoding/json"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// PersonalZaloDelivery is the public outcome of one route. The checkpoint's
// group IDs, account IDs and retry details stay on the server.
type PersonalZaloDelivery struct {
	Route  string `json:"route"`
	Status string `json:"status"`
}

func PersonalZaloDeliverySummary(event models.CloudifyOrderEvent) []PersonalZaloDelivery {
	status := event.InternbotDraftStatus
	if status == "" || (status == DeliveryPending && event.InternbotDraftProgress == "" && event.InternbotDraftAttempts == 0) {
		return nil
	}
	var progress internbotDraftProgress
	if json.Unmarshal([]byte(event.InternbotDraftProgress), &progress) != nil || len(progress.Targets) == 0 {
		return []PersonalZaloDelivery{{Route: "personal_zalo", Status: status}}
	}
	var deliveries []PersonalZaloDelivery
	knownFailure := false
	for _, route := range []string{"chatbot", "internbot"} {
		var total, sent int
		var pending, failed, partial bool
		for _, target := range progress.Targets {
			if target.Recipient.CustomerDelivery != (route == "chatbot") {
				continue
			}
			total++
			// Legacy text checkpoints record one successful send in NextPage.
			if target.Completed || (target.NextPage > 0 && target.Stopped == "" &&
				(status == DeliverySent || event.Kind != KindCreated || target.Recipient.HidePrices || target.TextOnly)) {
				sent++
				continue
			}
			pending = pending || (target.Stopped == "" && status == DeliveryPending)
			failed = failed || target.Stopped == DeliveryFailed ||
				(target.Stopped == "" && target.RetryFailed && status == DeliveryFailed)
			partial = partial || target.NextPage > 0
		}
		if total == 0 {
			continue
		}
		result := DeliverySkipped
		switch {
		case pending:
			result = DeliveryPending
		case sent == total:
			result = DeliverySent
		case sent > 0 || partial:
			result = "partial"
		case failed:
			result = DeliveryFailed
		}
		knownFailure = knownFailure || failed
		deliveries = append(deliveries, PersonalZaloDelivery{Route: route, Status: result})
	}
	if status == DeliveryFailed && !knownFailure {
		// Older checkpoints and failures before sending do not identify a route.
		deliveries = append(deliveries, PersonalZaloDelivery{Route: "personal_zalo", Status: DeliveryFailed})
	}
	return deliveries
}
