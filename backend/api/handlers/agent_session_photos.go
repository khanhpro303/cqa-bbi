package handlers

import (
	"context"
	"errors"
	"log"
	"net/http"
	"slices"
	"sync"

	"github.com/gin-gonic/gin"
	"golang.org/x/sync/errgroup"

	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// The faces of the agent runs: who asked, and the group. The page asks for them
// after it has the runs, so a slow provider never holds those back, and who may
// see a run may see its faces. A run without a photo keeps its initials.

// sessionFaces are the photos of one run.
type sessionFaces struct {
	Requester string `json:"requester,omitempty"`
	// Group is the one the run was asked in, else the one the customer buys for.
	Group string `json:"group,omitempty"`
}

// listPhotos answers {photos: {run id: faces}} for the page of the list with the
// same filters and cursor, leaving out the runs without a photo. It reads the
// list again rather than taking ids, so the same rules say which runs are seen.
// partial: time ran out before every provider had answered; what is missing is
// worth asking for again soon.
func (a AgentSessionsAPI) listPhotos(c *gin.Context) {
	q, ok := sessionQuery(c)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), conversationAvatarBudget)
	defer cancel()
	page, err := a.Hub.List(ctx, agentSessionViewer(c), q)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "agent_sessions_unavailable"})
		return
	}
	photos := sessionPhotos(ctx, a.Config, middleware.GetTenantID(c), page.Sessions)
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"photos": photos, "partial": ctx.Err() != nil})
}

// requesterPhoto answers {avatar, group_avatar, partial} for one run, "" for the
// one there is none of: a run opened by its link may not be on the list.
func (a AgentSessionsAPI) requesterPhoto(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), conversationAvatarBudget)
	defer cancel()
	session, _, err := a.Hub.Get(ctx, agentSessionViewer(c), c.Param("sessionId"))
	switch {
	case errors.Is(err, agentsession.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "agent_session_not_found"})
		return
	case err != nil:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "agent_sessions_unavailable"})
		return
	}
	faces := sessionPhotos(ctx, a.Config, middleware.GetTenantID(c), []agentsession.Session{*session})[session.ID]
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"avatar": faces.Requester, "group_avatar": faces.Group, "partial": ctx.Err() != nil})
}

// sessionPeer names a person or a group on a channel of the tenant.
type sessionPeer struct {
	channelID, threadType, id string
}

// sessionPhotos finds the photos as the Messages page does: a CQA user's own,
// the one CQA has of a staff member, then what the channel gives
// (peerPhotosOf), which is kept for both pages. Each person and group is looked
// up once, however many runs they are in.
func sessionPhotos(ctx context.Context, cfg *config.Config, tenantID string, sessions []agentsession.Session) map[string]sessionFaces {
	groups := sessionGroupPeers(ctx, tenantID, sessions)
	people := make(map[string]sessionPeer, len(sessions))
	byChannel, staff := map[string][]sessionPeer{}, map[string][]string{}
	add := func(peer sessionPeer) {
		if peer.channelID != "" && !slices.Contains(byChannel[peer.channelID], peer) {
			byChannel[peer.channelID] = append(byChannel[peer.channelID], peer)
		}
	}
	for _, session := range sessions {
		if peer, ok := groups[session.ID]; ok {
			add(peer)
		}
		person := session.Requester
		if person == nil || person.Kind == "user" || session.Channel == nil {
			continue
		}
		peer := sessionPeer{session.Channel.ID, personalZaloThreadUser, person.ID}
		people[session.ID] = peer
		add(peer)
		if person.Kind == "staff" && !slices.Contains(staff[peer.channelID], person.ID) {
			staff[peer.channelID] = append(staff[peer.channelID], person.ID)
		}
	}

	photos := channelFaces(ctx, cfg, tenantID, byChannel, staff)
	out := map[string]sessionFaces{}
	for _, session := range sessions {
		faces := sessionFaces{Requester: photos[people[session.ID]], Group: photos[groups[session.ID]]}
		if person := session.Requester; person != nil && person.Kind == "user" {
			faces.Requester = person.Avatar
		}
		if faces != (sessionFaces{}) {
			out[session.ID] = faces
		}
	}
	return out
}

// sessionGroupPeers names the Zalo group of each run: the one it was asked in,
// else that of the CRM group it was for, which may be on another channel.
func sessionGroupPeers(ctx context.Context, tenantID string, sessions []agentsession.Session) map[string]sessionPeer {
	peers := map[string]sessionPeer{}
	var ids []string
	for _, session := range sessions {
		switch {
		case session.ZaloGroupID != "":
			if session.Channel != nil {
				peers[session.ID] = sessionPeer{session.Channel.ID, personalZaloThreadGroup, session.ZaloGroupID}
			}
		case session.Group != nil && session.Group.ID != "":
			ids = append(ids, session.Group.ID)
		}
	}
	if len(ids) == 0 {
		return peers
	}
	// An archived group is still the one the run was for.
	var rows []models.CRMGroup
	if err := db.DB.WithContext(ctx).Unscoped().Select("id", "zalo_group_id", "channel_id").
		Where("tenant_id = ? AND id IN ? AND zalo_group_id <> ''", tenantID, ids).Find(&rows).Error; err != nil {
		log.Printf("[agent-sessions] groups for photos: tenant=%s err=%v", tenantID, err)
		return peers
	}
	for _, session := range sessions {
		if session.ZaloGroupID != "" || session.Group == nil {
			continue
		}
		if i := slices.IndexFunc(rows, func(row models.CRMGroup) bool { return row.ID == session.Group.ID }); i >= 0 {
			peers[session.ID] = sessionPeer{rows[i].ChannelID, personalZaloThreadGroup, rows[i].ZaloGroupID}
		}
	}
	return peers
}

// channelFaces reads the photos of the peers of each channel, the channels side
// by side.
func channelFaces(ctx context.Context, cfg *config.Config, tenantID string, byChannel map[string][]sessionPeer, staff map[string][]string) map[sessionPeer]string {
	found := map[sessionPeer]string{}
	if cfg == nil || len(byChannel) == 0 {
		return found
	}
	ids := make([]string, 0, len(byChannel))
	for id := range byChannel {
		ids = append(ids, id)
	}
	// A channel that is gone has no photos to give.
	var channels []models.Channel
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND id IN ?", tenantID, ids).Find(&channels).Error; err != nil {
		log.Printf("[agent-sessions] channels for photos: tenant=%s err=%v", tenantID, err)
		return found
	}
	var mu sync.Mutex
	var reads errgroup.Group
	for _, channel := range channels {
		reads.Go(func() error {
			photos := oneChannelFaces(ctx, cfg, channel, byChannel[channel.ID], staff[channel.ID])
			mu.Lock()
			defer mu.Unlock()
			for peer, url := range photos {
				found[peer] = url
			}
			return nil
		})
	}
	_ = reads.Wait()
	return found
}

func oneChannelFaces(ctx context.Context, cfg *config.Config, channel models.Channel, peers []sessionPeer, staff []string) map[sessionPeer]string {
	found := map[sessionPeer]string{}
	staff = slices.DeleteFunc(slices.Clone(staff), func(id string) bool { return !personalZaloUIDPattern.MatchString(id) })
	if len(staff) > 0 {
		saved, err := zaloStaffPhotos(db.DB.WithContext(ctx), channel, staff)
		if err != nil {
			log.Printf("[agent-sessions] staff photos: channel=%s err=%v", channel.ID, err)
		}
		for id, url := range saved {
			if url != "" {
				found[sessionPeer{channel.ID, personalZaloThreadUser, id}] = url
			}
		}
	}
	rest := make([]conversationPeer, 0, len(peers))
	for _, peer := range peers {
		if row := (conversationPeer{threadType: peer.threadType, id: peer.id}); found[peer] == "" && row.askable(channel) {
			rest = append(rest, row)
		}
	}
	photos := peerPhotosOf(ctx, cfg, channel, rest)
	for _, peer := range rest {
		if url := photos[peer.photoKey(channel)]; url != "" {
			found[sessionPeer{channel.ID, peer.threadType, peer.id}] = url
		}
	}
	return found
}
