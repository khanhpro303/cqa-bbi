package handlers

import (
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
)

func GetPersonalZaloAlertGroups(c *gin.Context) {
	channel, ok := getPersonalZaloImportChannel(c)
	if !ok {
		return
	}
	groups, err := personalzaloalerts.ListGroups(c.Request.Context(), channel, !canManagePersonalZaloBotMode(c))
	if err != nil {
		log.Printf("[personal-zalo-alert-groups] list for channel %s: %v", channel.ID, err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "personal_zalo_alert_groups_unavailable"})
		return
	}
	c.JSON(http.StatusOK, groups)
}

const maxJobAlertGroups = 50

// Job destinations and campaign alerts participate in the same owner/admin
// confirmation lifecycle as handover, complaint and internal work groups.
func notificationGroupIDs(meta map[string]any) ([]string, error) {
	ids, err := personalzaloalerts.ConfirmedGroups(meta["personal_zalo_notification_groups"])
	if err != nil || len(ids) > maxJobAlertGroups {
		return nil, personalzaloalerts.ErrConfirmationRequired
	}
	if enabled, _ := meta["campaign_alerts_enabled"].(bool); enabled {
		if id, _ := meta["campaign_alert_group_id"].(string); id != "" {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

var errPersonalZaloAlertConfirmationForbidden = errors.New("only an owner or admin can confirm a personal Zalo staff group")

func normalizePersonalZaloAlertConfirmations(channel models.Channel, merged map[string]any, canConfirm bool) error {
	raw, changed := merged[personalzaloalerts.ConfirmedGroupsKey]
	if !changed {
		return nil
	}
	confirmed, err := personalzaloalerts.ConfirmedGroups(raw)
	// Handover, complaint fallback, work default and one group per stream.
	if err != nil || len(confirmed) > customercases.MaxStreams+engine.MaxInternalWorkStreams+4+maxJobAlertGroups {
		return personalzaloalerts.ErrConfirmationRequired
	}
	previous, _ := decodeMetadataObject(channel.Metadata)
	previousConfirmed, _ := personalzaloalerts.ConfirmedGroups(previous[personalzaloalerts.ConfirmedGroupsKey])
	prior := make(map[string]bool, len(previousConfirmed))
	if id := personalzaloalerts.HandoverGroup(channel.Metadata); slices.Contains(previousConfirmed, id) {
		prior[id] = true
	}
	settings := customercases.ParseSettings(channel.Metadata)
	for _, stream := range settings.Streams {
		if slices.Contains(previousConfirmed, stream.PersonalZaloGroupID) {
			prior[stream.PersonalZaloGroupID] = true
		}
	}
	if fallback := settings.FallbackPersonalZaloGroupID; slices.Contains(previousConfirmed, fallback) {
		prior[fallback] = true
	}
	for _, id := range engine.ParseInternalWorkAlertSettings(channel.Metadata).PersonalGroupIDs() {
		if slices.Contains(previousConfirmed, id) {
			prior[id] = true
		}
	}

	oldIDs, _ := notificationGroupIDs(previous)
	for _, id := range oldIDs {
		if slices.Contains(previousConfirmed, id) {
			prior[id] = true
		}
	}
	selected := make(map[string]bool)
	ids, err := notificationGroupIDs(merged)
	if err != nil {
		return err
	}
	for _, id := range ids {
		selected[id] = true
	}
	if id, ok := merged[personalzaloalerts.HandoverGroupKey].(string); ok && strings.TrimSpace(id) != "" {
		selected[strings.TrimSpace(id)] = true
	}
	streams, _ := merged[customercases.MetaStreams].([]customercases.Stream)
	for _, stream := range streams {
		if stream.PersonalZaloGroupID != "" {
			selected[stream.PersonalZaloGroupID] = true
		}
	}
	if id, ok := merged[customercases.MetaFallbackPersonalGroup].(string); ok && strings.TrimSpace(id) != "" {
		selected[strings.TrimSpace(id)] = true
	}
	work, _ := merged[engine.MetaInternalWorkAlerts].(engine.InternalWorkAlertSettings)
	for _, id := range work.PersonalGroupIDs() {
		selected[id] = true
	}
	confirmed = slices.DeleteFunc(confirmed, func(id string) bool { return !selected[id] })
	for _, id := range confirmed {
		if !prior[id] && !canConfirm {
			return errPersonalZaloAlertConfirmationForbidden
		}
	}
	slices.Sort(confirmed)
	if len(confirmed) == 0 {
		delete(merged, personalzaloalerts.ConfirmedGroupsKey)
	} else {
		merged[personalzaloalerts.ConfirmedGroupsKey] = slices.Compact(confirmed)
	}
	return nil
}
