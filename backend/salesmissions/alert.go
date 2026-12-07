package salesmissions

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
)

const alertTimeout = 10 * time.Second

// sendGroupMessage delivers an alert through the Zalo OA the CRM group is
// linked to; replaced in tests.
var sendGroupMessage = func(ctx context.Context, oa models.Channel, zaloGroupID, text string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	raw, err := pkg.Decrypt(oa.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		return err
	}
	var creds channels.ZaloOACredentials
	if err := json.Unmarshal(raw, &creds); err != nil {
		return err
	}
	return zalotoken.NewAdapter(oa.ID, creds, cfg.EncryptionKey).SendGroupMessage(ctx, zaloGroupID, text)
}

// AlertText fills the editable alert template (AI Engine › Nhiệm vụ bán
// hàng) for a mission.
func AlertText(m models.SalesMission, result, note string, at time.Time) string {
	unit := unitText(m.Unit)
	quantity := m.AgreedQuantity
	if quantity <= 0 {
		quantity = m.Quantity
	}
	product := oneLine(m.ProductName)
	if product == "" {
		product = m.SKU
	}
	productText := fmt.Sprintf("%s (SKU %s)", product, m.SKU)
	quantityText := fmt.Sprintf("%d %s", quantity, unit)
	if IsLine(m) {
		productText = fmt.Sprintf("%s (cả dòng %s)", product, m.LineCode)
		if len(m.AgreedItems) > 0 && !sameItems(m.AgreedItems, MissionItems(m)) {
			quantityText += ": " + itemsText(m.AgreedItems, m.Unit, 10)
		}
	}
	vars := map[string]string{
		"ket_qua":  result,
		"nhiem_vu": oneLine(m.Title),
		"khach":    customerText(m.CustomerCode, m.CustomerName),
		"san_pham": productText,
		"so_luong": quantityText,
		"gia_chot": orderactions.FormatVND(m.AgreedPrice),
		"gia_chao": orderactions.FormatVND(m.OpeningPrice),
		"ghi_chu":  strings.TrimSpace(note),
		"ma_don":   m.OrderCode,
		"gio":      at.Format("15:04 02/01/2006"),
	}
	show := map[string]bool{
		"neu_gia":     m.AgreedPrice > 0,
		"neu_ghi_chu": strings.TrimSpace(note) != "",
		"neu_don":     m.OrderCode != "",
	}
	return engine.FillMessageTemplate(engine.TaskPromptInstructions(m.TenantID, engine.PromptSalesMissionAlert), vars, show)
}

// notify tells the mission's alert group and, as the sales coordinator's
// report setting says, the person in charge about a key event. It never
// fails the caller: the page shows the outcome either way.
func notify(ctx context.Context, m models.SalesMission, result, note string) {
	report(ctx, m, result, note, false)
}

// notifyOffer reports a price the bot offered, to the person in charge only
// and only when the sales coordinator reports every offer.
func notifyOffer(ctx context.Context, m models.SalesMission, note string) {
	report(ctx, m, "Bot chào giá "+orderactions.FormatVND(m.CurrentOffer), note, true)
}

func report(ctx context.Context, m models.SalesMission, result, note string, offer bool) {
	text := AlertText(m, result, note, now().In(tenantLocation(m.TenantID)))
	settings := agentsSalesSettings(ctx, m.TenantID)
	if m.Sandbox {
		// Test console: show what the person in charge would get, send nothing.
		if settings.Report == agents.SalesReportAll || (!offer && settings.Report == agents.SalesReportKey) {
			if err := addEvent(conn(ctx), &m, models.SalesMissionEvent{Kind: EventReportPreview, Actor: ActorSystem, Text: text}); err != nil {
				log.Printf("[sales-missions] sandbox %s report preview: %v", m.ID, err)
			}
		}
		return
	}
	if settings.Report == agents.SalesReportAll || (!offer && settings.Report == agents.SalesReportKey) {
		if _, err := sendToOwner(ctx, m.TenantID, ownerOf(m), settings, text); err != nil {
			log.Printf("[sales-missions] mission %s: report to person in charge not sent: %v", m.ID, err)
		}
	}
	if offer {
		return
	}
	if err := sendToGroup(ctx, m, text); err != nil {
		log.Printf("[sales-missions] mission %s: %s (alert group: %v)", m.ID, result, err)
	}
}

// agentsSalesSettings is replaced in tests.
var agentsSalesSettings = agents.SalesSettings
