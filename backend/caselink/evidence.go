// Package caselink carries verified ingress evidence for CRM case routing.
package caselink

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Evidence contains the current source messages. Adapters supply original
// message text and only provider-verified quote IDs, before AI processing.
type Evidence struct {
	Messages []Message `json:"messages,omitempty"`
}

type Message struct {
	ID      string `json:"id,omitempty"`
	Text    string `json:"text,omitempty"`
	QuoteID string `json:"quote_id,omitempty"`
}

var (
	hashToken = regexp.MustCompile(`#[\pL\pN_-]+`)
	receipt   = regexp.MustCompile(`^(?:KH|T)[0-9]{1,20}$`)
)

// Codes extracts exact CRM references of either kind. Different references
// must reach the caller so it can detect conflicts before updating a case.
func (e Evidence) Codes() []string {
	var out []string
	for _, message := range e.Messages {
		for _, token := range hashToken.FindAllString(message.Text, -1) {
			code := strings.ToUpper(token[1:])
			if receipt.MatchString(code) && !slices.Contains(out, code) {
				out = append(out, code)
			}
		}
	}
	return out
}

func (e Evidence) MessageIDs() []string {
	ids := make([]string, 0, len(e.Messages))
	for _, message := range e.Messages {
		ids = append(ids, message.ID)
	}
	return normalizeIDs(ids)
}

func (e Evidence) QuoteIDs() []string {
	ids := make([]string, 0, len(e.Messages))
	for _, message := range e.Messages {
		if message.QuoteID != message.ID {
			ids = append(ids, message.QuoteID)
		}
	}
	return normalizeIDs(ids)
}

// ForPermissionToken bounds the optional evidence carried in the shared MCP
// request header. Oversize input retains provenance IDs without partial proof.
func (e Evidence) ForPermissionToken() Evidence {
	const maxMessages = 8
	const maxEncodedBytes = 2048
	if len(e.Messages) <= maxMessages {
		data, err := json.Marshal(e)
		if err == nil && len(data) <= maxEncodedBytes {
			return e
		}
	}
	if len(e.Messages) != 1 {
		return Evidence{}
	}
	return Evidence{Messages: []Message{{ID: e.Messages[0].ID}}}
}

func normalizeIDs(ids []string) []string {
	var out []string
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || len(id) > 255 || strings.ContainsFunc(id, unicode.IsControl) || slices.Contains(out, id) {
			continue
		}
		out = append(out, id)
	}
	return out
}

// NewReceiptCode generates a receipt for insertion with its CRM case.
// The database enforces uniqueness within each tenant.
func NewReceiptCode(kind string) *string {
	prefix := "T"
	if kind == "complaint" {
		prefix = "KH"
	}
	var entropy [8]byte
	rand.Read(entropy[:])
	code := fmt.Sprintf("%s%012d", prefix, binary.BigEndian.Uint64(entropy[:])%1_000_000_000_000)
	return &code
}
