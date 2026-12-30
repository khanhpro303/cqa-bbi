package handlers

import (
	"context"
	"errors"
	"log"

	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/knowledge"
)

// Each is "true" when the workspace owner lets given work (of agents and
// personal assistants), or the in-app chat, use the company's Firecrawl account.
const (
	firecrawlAssistantsSetting = "knowledge_firecrawl_assistants"
	firecrawlAppChatSetting    = "knowledge_firecrawl_app_chat"
)

// usesWeb reports whether the owner switched setting on.
func usesWeb(ctx context.Context, tenantID, setting string) (bool, error) {
	var on int64
	err := db.DB.WithContext(ctx).Model(&models.AppSetting{}).
		Where("tenant_id = ? AND setting_key = ? AND value_plain = 'true'", tenantID, setting).Count(&on).Error
	return on > 0, err
}

// AssistantWeb is agenttask.Web over the company's Firecrawl account.
type AssistantWeb struct {
	// appChat: for the in-app chat, which has a switch of its own.
	appChat bool
}

func (w AssistantWeb) client(ctx context.Context, tenantID string) (*knowledge.FirecrawlClient, error) {
	setting, off := firecrawlAssistantsSetting, agenttask.ErrWebOff
	if w.appChat {
		setting, off = firecrawlAppChatSetting, agenttask.ErrChatWebOff
	}
	on, err := usesWeb(ctx, tenantID, setting)
	if err != nil {
		return nil, err
	}
	key, _, err := loadFirecrawlKey(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if !on || key == "" {
		return nil, off
	}
	return knowledge.NewFirecrawlClient(key), nil
}

func (w AssistantWeb) Search(ctx context.Context, tenantID, query string, limit int) ([]agenttask.WebPage, error) {
	client, err := w.client(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	found, err := client.SearchWeb(ctx, query, limit)
	if firecrawlAccount(err) || errors.Is(err, knowledge.ErrFirecrawlRefused) {
		return nil, agenttask.ErrWebAccount
	}
	pages := make([]agenttask.WebPage, len(found))
	for i, r := range found {
		pages[i] = agenttask.WebPage{Link: r.URL, Title: r.Title, Text: r.Excerpt}
	}
	return pages, err
}

func (w AssistantWeb) Read(ctx context.Context, tenantID, link string) (agenttask.WebPage, error) {
	client, err := w.client(ctx, tenantID)
	if err != nil {
		return agenttask.WebPage{}, err
	}
	page, err := client.ReadPage(ctx, link)
	switch {
	case err == nil, errors.Is(err, knowledge.ErrFirecrawlBusy), errors.Is(err, knowledge.ErrFirecrawlUnreachable):
	case firecrawlAccount(err):
		err = agenttask.ErrWebAccount
	default: // the website's doing, a slow one's too
		log.Printf("[my-assistants] tenant %s: read a web page: %v", tenantID, err)
		err = agenttask.ErrWebPage
	}
	return agenttask.WebPage{Link: link, Title: page.Title, Text: page.Text, Partial: page.Partial}, err
}

// firecrawlAccount: the company has to put its account right.
func firecrawlAccount(err error) bool {
	return errors.Is(err, knowledge.ErrFirecrawlKey) || errors.Is(err, knowledge.ErrFirecrawlCredits)
}
