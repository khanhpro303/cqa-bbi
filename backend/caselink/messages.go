package caselink

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/db/models"
)

type Scope struct {
	TenantID, ChannelID, ThreadType, ThreadID string
}

func (s Scope) valid() bool {
	return strings.TrimSpace(s.TenantID) != "" && strings.TrimSpace(s.ChannelID) != "" &&
		(s.ThreadType == "user" || s.ThreadType == "group") && strings.TrimSpace(s.ThreadID) != ""
}

func (s Scope) messageKey(messageID string) string {
	hash := sha256.New()
	for _, value := range []string{s.TenantID, s.ChannelID, s.ThreadType, s.ThreadID, messageID} {
		fmt.Fprintf(hash, "%d:%s", len(value), value)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// SaveMessages records provenance in the same transaction as the CRM event.
func SaveMessages(tx *gorm.DB, scope Scope, caseID string, ids []string, at time.Time) error {
	if !scope.valid() || caseID == "" {
		return nil
	}
	var links []models.CaseMessageLink
	for _, messageID := range normalizeIDs(ids) {
		key := scope.messageKey(messageID)
		hash := sha256.Sum256([]byte(key + caseID))
		links = append(links, models.CaseMessageLink{
			ID: hex.EncodeToString(hash[:]), ScopeKey: key, CaseID: caseID, CreatedAt: at,
		})
	}
	if len(links) == 0 {
		return nil
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&links).Error
}

// QuotedCaseIDs resolves native references within the ingress conversation.
// The caller applies the case kind, access and status policy to these IDs.
func QuotedCaseIDs(tx *gorm.DB, scope Scope, quoteIDs []string) ([]string, error) {
	if !scope.valid() {
		return nil, nil
	}
	var keys []string
	for _, id := range normalizeIDs(quoteIDs) {
		keys = append(keys, scope.messageKey(id))
	}
	if len(keys) == 0 {
		return nil, nil
	}
	var caseIDs []string
	err := tx.Model(&models.CaseMessageLink{}).Where("scope_key IN ?", keys).Distinct().Pluck("case_id", &caseIDs).Error
	return caseIDs, err
}
