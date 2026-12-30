package engine

import (
	"context"
	"fmt"
	"log"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// AnswerInternalWorkAlert handles a private message that quotes what the bot
// sent about a work (an alert, an assignment, a reminder) where no Đồng nghiệp
// agent serves the sender (see ReadQuotedWork): it notes the message on the
// work, tells the staff member who gave the work, and returns what to answer
// the sender. handled is false when the quoted message is not about a work of
// this chat; the message then belongs to the usual flow. So does the message
// of someone not in charge while the bot is listening to them (botListening):
// they may well be asking the bot. The work stays open: only a person changes
// its status.
func AnswerInternalWorkAlert(ctx context.Context, input casework.AlertReply, botListening bool) (reply string, handled bool, err error) {
	input.Text = RedactPersonalZaloSecrets(input.Text)
	out, err := casework.RecordAlertReply(ctx, input)
	if err != nil || out.Status == casework.AlertReplyUnknown || out.Status == casework.AlertReplyNotAssignee && botListening {
		return "", false, err
	}
	ref := "việc #" + out.Work.DisplayRef()
	switch out.Status {
	case casework.AlertReplyNoAccount:
		return "Zalo của bạn chưa gắn với tài khoản CQA nên mình chưa ghi chú được vào " + ref +
			". Bạn nhờ quản trị viên gắn tài khoản rồi trả lời lại tin báo việc nhé.", true, nil
	case casework.AlertReplyNotAssignee:
		if name := out.Work.AssigneeName; name != "" {
			return fmt.Sprintf("Mình chưa ghi chú tin này: %s do %s phụ trách. Bạn nhắn trực tiếp cho %s nhé.", ref, name, name), true, nil
		}
		return "Mình chưa ghi chú tin này: " + ref + " chưa có người phụ trách. Bạn nhờ quản lý giao việc trước nhé.", true, nil
	case casework.AlertReplyClosed:
		reopen := "bạn mở lại ở trang Việc nội bộ nhé."
		if out.AssignerName != "" {
			reopen = "bạn nhờ " + out.AssignerName + " mở lại nhé."
		}
		return "Mình chưa ghi chú tin này: " + ref + " đã đóng. Nếu cần làm tiếp, " + reopen, true, nil
	}
	giver, told := informWorkGiver(ctx, out)
	return workNotedAnswer(out.Work, out.AssignerName, giver, told), true, nil
}

// workNotedAnswer tells the sender that their message is on the work: for the
// one who assigned it to read there, or after its giver was told, or not.
func workNotedAnswer(work models.CustomerCase, assigner, giver string, told bool) string {
	reply := "Đã ghi chú vào việc #" + work.DisplayRef()
	switch {
	case assigner != "":
		reply += " để " + assigner + " theo dõi."
	case told:
		reply += " và đã báo " + giver + "."
	case giver != "":
		reply += " nhưng mình chưa nhắn được cho " + giver + ", bạn nhắn trực tiếp giúp nhé."
	default:
		reply += "."
	}
	return reply + " Việc vẫn đang mở, xong thì bạn cập nhật trạng thái ở trang Việc nội bộ nhé."
}

// informWorkGiver is tellWorkGiver for a note that is already saved: the sender
// must know that it is, whoever else could not be told.
func informWorkGiver(ctx context.Context, noted casework.AlertReplyResult) (giver string, told bool) {
	giver, told, err := tellWorkGiver(ctx, noted)
	if err != nil {
		log.Printf("[internal-work-alert] work %s: %v", noted.Work.ID, err)
		return "người giao việc", false
	}
	return giver, told
}

// tellWorkGiver sends the note to the staff member whose message opened the
// work, through the usual update notice. It names no one when a customer
// opened it, since a customer never receives an internal note, or when the
// writer gave the work to themselves.
func tellWorkGiver(ctx context.Context, noted casework.AlertReplyResult) (name string, told bool, err error) {
	work := noted.Work
	if work.WorkSource == casework.ManagedWorkSource {
		return "", false, nil // the assigner has progress reports of their own
	}
	giver, err := casework.VerifiedMentionAssignee(db.DB.WithContext(ctx), work.TenantID, work.ChannelID, work.ZaloUserID, work.ReporterName)
	if err != nil {
		return "", false, fmt.Errorf("find who gave work %s: %w", work.ID, err)
	}
	if giver.AssigneeID == "" && giver.AssigneeWhitelistID == "" || giver.AssigneeID == noted.StaffUserID {
		return "", false, nil
	}
	name = firstNonEmpty(giver.AssigneeName, "người giao việc")
	if giver.AssigneeWhitelistID == "" {
		return name, false, nil
	}
	var channel models.Channel
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND id = ?", work.TenantID, work.ChannelID).Take(&channel).Error; err != nil {
		return "", false, fmt.Errorf("load channel of work %s: %w", work.ID, err)
	}
	settings := InternalWorkAlertSettings{Enabled: true, DefaultStaffID: giver.AssigneeWhitelistID}
	return name, NotifyInternalWorkFollowup(ctx, channel, settings, casework.Result{Work: work, Event: noted.Event}), nil
}

// SendInternalWorkAlertAnswer answers a reply to a work alert on a personal
// Zalo outside the turn's own answer. It takes the route of the alerts, which
// does not wait for the turn to end and sends one answer per message, however
// often the turn is retried.
func SendInternalWorkAlertAnswer(ctx context.Context, channel models.Channel, recipient, turnID, body string) error {
	_, err := sendPersonalInternalWorkDM(ctx, channel, recipient, "alert-answer:"+turnID, body)
	return err
}

// DeliverOAInternalWorkAlertAnswer uses the existing delivery claim because OA
// has no provider idempotency key for a reply sent by a retried worker.
func DeliverOAInternalWorkAlertAnswer(ctx context.Context, channel models.Channel, recipient, messageID string, send func() error) {
	key := "zalo_work_alert_oa_answer:" + zaloWorkDigest(channel.TenantID, channel.ID, recipient, messageID)
	deliverUnansweredHandover(ctx, db.RedisClient, key, send)
}
