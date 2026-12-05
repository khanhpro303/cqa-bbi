package salesmissions

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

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
	vars := map[string]string{
		"ket_qua":  result,
		"nhiem_vu": oneLine(m.Title),
		"khach":    customerText(m.CustomerCode, m.CustomerName),
		"san_pham": fmt.Sprintf("%s (SKU %s)", product, m.SKU),
		"so_luong": fmt.Sprintf("%d %s", quantity, unit),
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

// notify tells the mission's staff group about an outcome. It never fails the
// caller: the page shows the outcome either way.
func notify(ctx context.Context, m models.SalesMission, result, note string) {
	groupID := strings.TrimSpace(m.AlertGroupID)
	if groupID == "" {
		log.Printf("[sales-missions] mission %s: %s (no alert group)", m.ID, result)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), alertTimeout)
	defer cancel()
	var group models.CRMGroup
	if err := conn(ctx).Where("id = ? AND tenant_id = ?", groupID, m.TenantID).First(&group).Error; err != nil || strings.TrimSpace(group.ZaloGroupID) == "" {
		log.Printf("[sales-missions] mission %s alert group %s unusable: %v", m.ID, groupID, err)
		return
	}
	var oa models.Channel
	if err := conn(ctx).Where("id = ? AND tenant_id = ? AND channel_type = ? AND is_active = ?", group.ChannelID, m.TenantID, "zalo_oa", true).
		First(&oa).Error; err != nil {
		log.Printf("[sales-missions] mission %s alert group %s has no active Zalo OA: %v", m.ID, groupID, err)
		return
	}
	loc, err := time.LoadLocation(engine.TenantTimezone(m.TenantID))
	if err != nil || loc == nil {
		loc = time.Local
	}
	text := AlertText(m, result, note, now().In(loc))
	if err := sendGroupMessage(ctx, oa, group.ZaloGroupID, text); err != nil {
		log.Printf("[sales-missions] mission %s alert to group %s failed: %v", m.ID, groupID, err)
	}
}
