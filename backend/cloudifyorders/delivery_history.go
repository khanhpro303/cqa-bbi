package cloudifyorders

import (
	"encoding/json"
	"slices"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// PersonalZaloDelivery is the public outcome of one route. The checkpoint's
// group IDs, account IDs and retry details stay on the server.
type PersonalZaloDelivery struct {
	Route   string   `json:"route"`
	Status  string   `json:"status"`
	Reasons []string `json:"reasons,omitempty"`
}

func PersonalZaloDeliverySummary(event models.CloudifyOrderEvent) []PersonalZaloDelivery {
	status := event.InternbotDraftStatus
	if status == "" || (status == DeliveryPending && event.InternbotDraftProgress == "" && event.InternbotDraftAttempts == 0) {
		return nil
	}
	eventReason := personalZaloEventSkipReason(event)
	var progress internbotDraftProgress
	if json.Unmarshal([]byte(event.InternbotDraftProgress), &progress) != nil || len(progress.Targets) == 0 {
		delivery := PersonalZaloDelivery{Route: "personal_zalo", Status: status}
		if eventReason != "" {
			delivery.Reasons = []string{eventReason}
		}
		return []PersonalZaloDelivery{delivery}
	}
	var deliveries []PersonalZaloDelivery
	knownFailure := false
	for _, route := range []string{"chatbot", "internbot"} {
		var total, sent int
		var pending, failed, partial bool
		var reasons []string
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
			reason := target.SkipReason
			if target.Stopped == "" {
				reason = eventReason
			}
			if reason != "" && !slices.Contains(reasons, reason) {
				reasons = append(reasons, reason)
			}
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
		if result != DeliverySkipped {
			reasons = nil
		}
		deliveries = append(deliveries, PersonalZaloDelivery{Route: route, Status: result, Reasons: reasons})
	}
	if status == DeliveryFailed && !knownFailure {
		// Older checkpoints and failures before sending do not identify a route.
		deliveries = append(deliveries, PersonalZaloDelivery{Route: "personal_zalo", Status: DeliveryFailed})
	}
	return deliveries
}

// Old delivery-list rows can show the shared event setting recorded by OA
// when neither sender proceeded. Other OA reasons are not personal Zalo evidence.
func personalZaloEventSkipReason(event models.CloudifyOrderEvent) string {
	if event.InternbotDraftStatus != DeliverySkipped {
		return ""
	}
	if event.InternbotDraftSkipReason != nil {
		return *event.InternbotDraftSkipReason
	}
	if IsDeliveryKind(event.Kind) && event.InternbotDraftProgress == "" && event.InternbotDraftAttempts == 0 &&
		event.DeliveryStatus == DeliverySkipped && event.DeliveryNote == "kind_off" {
		return "legacy_shared_kind_off"
	}
	return ""
}

// DeliveryEventOrderCodes returns the full list before the event's display code
// was shortened to fit OrderCode. An empty result lets history use the saved code.
func DeliveryEventOrderCodes(event models.CloudifyOrderEvent) []string {
	if !IsDeliveryKind(event.Kind) {
		return nil
	}
	return deliveryOrderCodes(DeliveryEventLines(event))
}
