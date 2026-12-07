package orderactions

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
)

// ZaloHandoverOutcome separates customer replies and internal evidence.
// OrderDraft marks a real confirmation draft (or an Internbot preview).
type ZaloHandoverOutcome struct {
	StaffEvidence string
	Reply         string
	Handled       bool
	OrderDraft    bool
}

const ZaloHandoverOrderChoiceCommand = "CHỌN ĐƠN"

func IsZaloHandoverOrderChoice(text string) bool {
	_, _, ok := ParseZaloHandoverOrderChoice(text)
	return ok
}

// ParseZaloHandoverOrderChoice recognizes a dedicated order selection. Unlike
// XÁC NHẬN, selecting an order is never authorization to write ERP.
func ParseZaloHandoverOrderChoice(text string) (orderCode, choiceID string, ok bool) {
	fields := strings.Fields(text)
	if len(fields) != 4 || normalize(strings.Join(fields[:2], " ")) != "chon don" || len(fields[3]) != 8 {
		return "", "", false
	}
	if _, err := hex.DecodeString(fields[3]); err != nil {
		return "", "", false
	}
	return fields[2], strings.ToUpper(fields[3]), true
}

// ZaloOrderNoteRevisionField is persisted with automated OA drafts and is
// stripped from their Cloudify payload at commit.
const ZaloOrderNoteRevisionField = "_cqa_oa_order_note_revision"

// ZaloOrderNoteRevision fingerprints the ERP row that the draft was based on.
func ZaloOrderNoteRevision(row map[string]any) string {
	raw, err := json.Marshal(row)
	if err != nil || len(row) == 0 {
		return ""
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}
