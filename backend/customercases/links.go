package customercases

import (
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/caselink"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// verifiedComplaintCandidates passes at most one independently verified case
// to the classifier. Candidate search for bot context keeps its normal limit.
func verifiedComplaintCandidates(tx *gorm.DB, r Report) ([]models.CustomerCase, error) {
	source := complaintSource(r)
	codes := source.Codes()
	quotes := source.QuoteIDs()
	if r.Source == SourceSummary && len(codes) == 0 && len(quotes) == 0 {
		// An exact, attributable transcript message can already be behind
		// the case recorded live from that same message.
		quotes = source.MessageIDs()
	}
	if (len(codes) == 0 && len(quotes) == 0) || len(codes) > 1 || len(quotes) > 1 {
		return nil, nil
	}

	customerCode := r.CustomerCode
	if r.SubjectOnly {
		customerCode = ""
	}
	query := scopedComplaintCandidates(tx, r.TenantID, r.ChannelID, r.SubjectType, r.SubjectID,
		customerCode, r.settings.ResolvedWindow(), r.MatchCustomerOnly)
	if r.SubjectType == "user" && r.ChannelID != "" && !r.MatchCustomerOnly {
		// User IDs are channel-local. Only a verified CRM customer can
		// establish continuity across channels.
		if customerCode == "" {
			query = query.Where("channel_id = ?", r.ChannelID)
		} else {
			query = query.Where("(channel_id = ? OR (customer_code = ? AND private = ?))", r.ChannelID, customerCode, false)
		}
	}
	if len(codes) == 1 {
		query = query.Where("receipt_code = ?", codes[0])
	}
	if len(quotes) == 1 {
		caseIDs, err := caselink.QuotedCaseIDs(tx, complaintLinkScope(r), quotes)
		if err != nil || len(caseIDs) == 0 || (len(codes) == 0 && len(caseIDs) != 1) {
			return nil, err
		}
		// Both signals must agree when a quoted message and receipt are present.
		query = query.Where("id IN ?", caseIDs)
	}
	if r.SubjectType == "user" && customerCode != "" {
		// The same Zalo inbox can be relinked to a different ERP customer.
		query = query.Where("customer_code IN ?", []string{customerCode, ""})
	}
	var cases []models.CustomerCase
	if err := query.Limit(2).Find(&cases).Error; err != nil || len(cases) != 1 {
		return nil, err
	}
	return cases, nil
}

func complaintLinkScope(r Report) caselink.Scope {
	threadType, threadID := r.SubjectType, r.SubjectID
	if r.ZaloGroupID != "" {
		// A guest's complaint is owned by the guest, but its native Zalo
		// message IDs are still scoped to the actual group they wrote in.
		threadType, threadID = "group", r.ZaloGroupID
	}
	return caselink.Scope{TenantID: r.TenantID, ChannelID: r.ChannelID, ThreadType: threadType, ThreadID: threadID}
}

func complaintSource(r Report) caselink.Evidence {
	source := r.LinkEvidence
	if len(source.Messages) <= 1 {
		return source
	}
	// One collected turn may contain independent problems. Only a single
	// attributable source can prove the target of this particular report.
	evidence := strings.Join(strings.Fields(r.Evidence), " ")
	if evidence == "" {
		evidence = strings.Join(strings.Fields(r.Detail), " ")
	}
	if evidence == "" {
		return caselink.Evidence{}
	}
	var selected caselink.Evidence
	for _, message := range source.Messages {
		if strings.Contains(strings.Join(strings.Fields(message.Text), " "), evidence) {
			selected.Messages = append(selected.Messages, message)
		}
	}
	if len(selected.Messages) == 1 {
		return selected
	}
	return caselink.Evidence{}
}

func saveComplaintMessageLinks(tx *gorm.DB, c models.CustomerCase, r Report, at time.Time) error {
	return caselink.SaveMessages(tx, complaintLinkScope(r), c.ID, complaintSource(r).MessageIDs(), at)
}

// Use current, attributable photos for an update. The recent conversation
// window is useful for initial intake, but may include other requests.
func complaintFollowupImages(r Report) []models.CaseImage {
	source := complaintSource(r)
	sourceIDs := source.MessageIDs()
	quotes := source.QuoteIDs()
	for _, message := range r.LinkEvidence.Messages {
		if message.QuoteID != "" && slices.Contains(quotes, message.QuoteID) && strings.TrimSpace(message.Text) == "" {
			sourceIDs = append(sourceIDs, message.ID)
		}
	}
	var result []models.CaseImage
	for _, image := range r.Images {
		if image.SourceMessageID == "" || slices.Contains(sourceIDs, image.SourceMessageID) {
			result = append(result, image)
		}
	}
	return result
}
