package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/drivekb"
)

// The page behind the link that the bot on Zalo gives for a note draft that is
// too long to read there, is for customers, or changes who reads the note. It
// shows the card of the in-app chat, and only a press on it saves. The link
// itself proves nothing: the person signs in, and only whose draft it is sees it.

// RegisterSecondBrainRoutes mounts the routes of that page.
func RegisterSecondBrainRoutes(tenant *gin.RouterGroup) {
	drafts := tenant.Group("/second-brain/drafts/:draftId", middleware.RequirePermission(models.PermSecondBrain, "w"))
	drafts.GET("", showNoteDraft)
	drafts.POST("/confirm", confirmNoteDraft)
	drafts.POST("/dismiss", dismissNoteDraft)
}

// draftOnPage reads the draft a link names for the signed-in person, as things
// are now.
func draftOnPage(ctx context.Context, person workspacePerson, id string) (drivekb.Draft, error) {
	if err := agentswitch.Require(db.DB.WithContext(ctx), person.tenantID); err != nil {
		return drivekb.Draft{}, err
	}
	b, err := appChatSecondBrain(person)
	if err != nil {
		return drivekb.Draft{}, err
	}
	return b.vault.DraftOnPage(ctx, person.tenantID, b.trainer(ctx), id)
}

// noteDraftView is d as an action of the in-app chat, whose card shows it.
func noteDraftView(d drivekb.Draft) appChatActionJSON {
	now := time.Now()
	action := models.AppChatAction{ID: d.ID, Tool: agents.ToolSecondBrainDraft, Status: appchat.Pending, ExpiresAt: d.ExpiresAt}
	card := appChatCard{Subject: d.Path}
	switch state := noteState(d.DriveNoteDraft, now); state.name {
	case noteWaiting:
		card = appChatNoteCard(d)
	case noteSaved:
		action.Status, action.Result = appchat.Succeeded, state.text
	case noteSaving:
		action.Status, action.Result = appchat.Unknown, state.text
	default:
		action.Status, action.Result = appchat.Refused, state.text
	}
	action.Card, _ = json.Marshal(card)
	return appChatActionView(action, now)
}

func noteDraftFail(c *gin.Context, err error) {
	var refusal *drivekb.Refusal
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound), errors.Is(err, drivekb.ErrNoNote):
		c.JSON(http.StatusNotFound, gin.H{"error": "note_draft_not_found"})
	case errors.Is(err, agentswitch.ErrOff):
		c.JSON(http.StatusConflict, gin.H{"error": "ai_agents_off"})
	case errors.As(err, &refusal):
		c.JSON(http.StatusConflict, gin.H{"error": refusal.Code, "message": refusal.Message})
	default:
		agentServerError(c, "show a note draft", err)
	}
}

func showNoteDraft(c *gin.Context) {
	d, err := draftOnPage(c.Request.Context(), requestPerson(c), c.Param("draftId"))
	if err != nil {
		noteDraftFail(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"action": noteDraftView(d)})
}

func confirmNoteDraft(c *gin.Context) {
	ctx, person := c.Request.Context(), requestPerson(c)
	d, err := draftOnPage(ctx, person, c.Param("draftId"))
	if err != nil {
		noteDraftFail(c, err)
		return
	}
	if d.Status == models.NoteDraft {
		// Once started it finishes, whatever the page does.
		save, cancel := context.WithTimeout(context.WithoutCancel(ctx), appSaveWait+10*time.Second)
		defer cancel()
		b, err := appChatSecondBrain(person)
		if err == nil {
			d.DriveNoteDraft, err = b.vault.SaveDraft(save, person.tenantID, person.userID, d.ID, appSaveWait)
		}
		if err != nil {
			agentServerError(c, "save a note draft", err)
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"action": noteDraftView(d)})
}

func dismissNoteDraft(c *gin.Context) {
	ctx, person := c.Request.Context(), requestPerson(c)
	d, err := drivekb.GetDraft(ctx, person.tenantID, person.userID, c.Param("draftId"))
	if err == nil && d.Code != models.NoteOnPage {
		err = gorm.ErrRecordNotFound
	}
	dropped := false
	if err == nil {
		if dropped, err = drivekb.DropDraft(ctx, person.tenantID, person.userID, d.ID); err == nil {
			d, err = drivekb.GetDraft(ctx, person.tenantID, person.userID, d.ID)
		}
	}
	if err != nil {
		noteDraftFail(c, err)
		return
	}
	view := noteDraftView(drivekb.Draft{DriveNoteDraft: d})
	if dropped {
		view.Status, view.Result = appchat.Dismissed, ""
	}
	c.JSON(http.StatusOK, gin.H{"action": view})
}
