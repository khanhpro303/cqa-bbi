package handlers

import (
	"context"
	"errors"

	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/knowledge"
)

// firecrawlAssistantsSetting is "true" when the workspace owner lets personal
// assistants use the company's Firecrawl account.
const firecrawlAssistantsSetting = "knowledge_firecrawl_assistants"

func assistantsUseWeb(ctx context.Context, tenantID string) (bool, error) {
	var on int64
	err := db.DB.WithContext(ctx).Model(&models.AppSetting{}).
		Where("tenant_id = ? AND setting_key = ? AND value_plain = 'true'", tenantID, firecrawlAssistantsSetting).Count(&on).Error
	return on > 0, err
}

// AssistantWeb is agenttask.Web over the company's Firecrawl account.
type AssistantWeb struct{}

func (AssistantWeb) client(ctx context.Context, tenantID string) (*knowledge.FirecrawlClient, error) {
	on, err := assistantsUseWeb(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	key, _, err := loadFirecrawlKey(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if !on || key == "" {
		return nil, agenttask.ErrWebOff
	}
	return knowledge.NewFirecrawlClient(key), nil
}

func (w AssistantWeb) Search(ctx context.Context, tenantID, query string, limit int) ([]agenttask.WebPage, error) {
	client, err := w.client(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	found, err := client.SearchWeb(ctx, query, limit)
	if errors.Is(err, knowledge.ErrFirecrawlRefused) || errors.Is(err, knowledge.ErrFirecrawlCredits) {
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
	case errors.Is(err, knowledge.ErrFirecrawlCredits):
		err = agenttask.ErrWebAccount
	case errors.Is(err, knowledge.ErrFirecrawlRefused), errors.Is(err, knowledge.ErrFirecrawlPage):
		err = agenttask.ErrWebPage
	}
	return agenttask.WebPage{Link: link, Title: page.Title, Text: page.Text}, err
}
