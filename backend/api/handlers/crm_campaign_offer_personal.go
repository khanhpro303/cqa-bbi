package handlers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"log"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/engine"
)

// personalZaloImageMaxBytes is the gateway's limit for one PNG page.
const personalZaloImageMaxBytes = 2 << 20

// campaignOfferImageRoot is where stored campaign images are read from
// (tests point it at a temporary folder).
var campaignOfferImageRoot = campaignFilesBase

// sendCampaignOfferPersonalNotice posts a product offer through a personal
// Zalo channel, to the same destinations and after the same checks as debt
// notices and Cloudify order notices. The offer's images follow the text to
// the same destination, one PNG message each.
func sendCampaignOfferPersonalNotice(cfg *config.Config) func(context.Context, engine.CampaignOfferNotice) (engine.CampaignOfferPersonalResult, error) {
	return func(ctx context.Context, notice engine.CampaignOfferNotice) (engine.CampaignOfferPersonalResult, error) {
		sender, ok := NewPersonalZaloOrderDraftSender(cfg).(*personalZaloOrderDraftSender)
		if !ok || sender == nil {
			return engine.CampaignOfferPersonalResult{Status: engine.CampaignDebtFailed}, errors.New("offer_personal_gateway_unavailable")
		}
		status, to, err := sendPersonalCampaignText(ctx, sender, personalCampaignText{
			TenantID: notice.TenantID, ChannelID: notice.ChannelID, ZaloGroupID: notice.ZaloGroupID,
			CustomerCode: notice.CustomerCode, DeliveryID: notice.DeliveryID, At: notice.At, ErrorPrefix: "offer",
			Text: func(to cloudifyorders.InternbotDraftRecipient) string {
				if to.CustomerDelivery {
					return notice.Text
				}
				return notice.DraftText
			},
		})
		result := engine.CampaignOfferPersonalResult{Status: status}
		if status != engine.CampaignDebtSent || to == nil {
			return result, err
		}
		for i, rel := range notice.Images {
			if ctx.Err() != nil {
				break
			}
			if !engine.ValidCampaignImage(notice.TenantID, rel) || i >= len(notice.Captions) {
				log.Printf("[campaign] offer image %q skipped: not a campaign image", rel)
				continue
			}
			page, err := campaignImagePNG(filepath.Join(campaignOfferImageRoot, filepath.Clean("/"+rel)))
			if err != nil {
				log.Printf("[campaign] offer image %q skipped: %v", rel, err)
				continue
			}
			sum := sha256.Sum256([]byte(notice.DeliveryID + ":" + to.GroupID + ":image:" + strconv.Itoa(i)))
			filename := fmt.Sprintf("chao-hang-%d.png", i+1)
			if err := sender.SendPage(ctx, notice.TenantID, notice.CustomerCode, notice.At, *to, hex.EncodeToString(sum[:]), filename, page, notice.Captions[i]); err != nil {
				log.Printf("[campaign] offer image %q not sent: %v", rel, err)
				continue
			}
			result.ImagesSent++
		}
		return result, nil
	}
}

// campaignImagePNG turns a stored campaign image (JPEG, PNG, WebP or GIF)
// into a PNG the personal Zalo gateway accepts, scaling it down until it
// fits the gateway's size limit.
func campaignImagePNG(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("image cannot be read")
	}
	if len(data) == 0 || len(data) > 25<<20 {
		return nil, errors.New("image size is unsupported")
	}
	meta, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || meta.Width <= 0 || meta.Height <= 0 || int64(meta.Width)*int64(meta.Height) > 20_000_000 {
		return nil, errors.New("image cannot be decoded or is too large")
	}
	if format == "png" && len(data) <= personalZaloImageMaxBytes {
		return data, nil
	}
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("image is invalid")
	}
	longest := max(meta.Width, meta.Height)
	encoder := png.Encoder{CompressionLevel: png.BestCompression}
	for _, maxSide := range []int{2048, 1600, 1280, 1024, 800, 640} {
		if maxSide > longest && maxSide != 2048 {
			continue
		}
		side := min(longest, maxSide)
		bounds := image.Rect(0, 0, max(1, meta.Width*side/longest), max(1, meta.Height*side/longest))
		canvas := image.NewRGBA(bounds)
		// Transparent areas turn white, as on Zalo OA uploads.
		draw.Draw(canvas, bounds, image.NewUniform(color.White), image.Point{}, draw.Src)
		draw.CatmullRom.Scale(canvas, bounds, decoded, decoded.Bounds(), draw.Over, nil)
		var encoded bytes.Buffer
		if err := encoder.Encode(&encoded, canvas); err != nil {
			return nil, errors.New("could not encode image")
		}
		if encoded.Len() <= personalZaloImageMaxBytes {
			return encoded.Bytes(), nil
		}
	}
	return nil, errors.New("image does not fit the personal Zalo limit")
}

// RegisterCampaignOfferSender wires the personal Zalo sender of product
// offers into the campaign engine.
func RegisterCampaignOfferSender(cfg *config.Config) {
	engine.RegisterCampaignOfferPersonalSender(sendCampaignOfferPersonalNotice(cfg))
}
