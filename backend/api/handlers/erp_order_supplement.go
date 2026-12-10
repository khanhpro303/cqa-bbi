package handlers

import (
	"context"
	"errors"
	"strings"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

type orderFamilyCheck func(context.Context, *models.OrderAction, string) error

func liveOrderFamilyCheck(client *pkg.CloudifyClient) orderFamilyCheck {
	if client == nil {
		return nil
	}
	return func(ctx context.Context, action *models.OrderAction, parent string) error {
		id, err := cloudifyorders.OrderFamilyCustomerID(ctx, db.DB, action.TenantID, action.CustomerERPMA)
		if err != nil {
			return err
		}
		_, err = cloudifyorders.NextSupplementOrderCode(ctx, client, id, parent, false)
		return err
	}
}

func supplementalOrderParent(rawCode string) (string, error) {
	if strings.TrimSpace(rawCode) == "" {
		return "", nil
	}
	parent, _, ok := cloudifyorders.SplitOrderCode(rawCode)
	if !ok || len(parent) > 62 {
		return "", refuse("Anh/chị cho em mã đơn gốc hoặc mã đơn con, ví dụ DH1234567 hoặc DH1234567-2, để em kiểm tra đơn thêm nhé.")
	}
	return parent, nil
}

func validateSupplementOrder(ctx context.Context, action *models.OrderAction, parent string, checkFamily orderFamilyCheck) error {
	if checkFamily == nil {
		return refuse("Em chưa kiểm tra được các đơn của mã %s trên Cloudify. Anh/chị thử lại sau giúp em nhé.", parent)
	}
	err := checkFamily(ctx, action, parent)
	switch {
	case errors.Is(err, cloudifyorders.ErrOrderFamilyNotFound):
		return refuse("Em chưa tìm được đơn gốc %s khớp với tài khoản đặt hàng. Anh/chị kiểm tra lại mã giúp em nhé.", parent)
	case errors.Is(err, cloudifyorders.ErrOrderFamilyPending):
		return refuse("Đơn %s vẫn còn đơn chờ duyệt. Anh/chị có thể yêu cầu sửa đúng mã đơn đang mở, hoặc chốt đơn thêm sau khi các đơn trước được duyệt.", parent)
	}
	return err
}
