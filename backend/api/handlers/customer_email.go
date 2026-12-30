package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log"
	"net/mail"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/notifications"
)

// An email the AI writes to a customer (agents.ToolEmailCustomer). The AI only
// words it: the address is the one the ERP has for the customer, the sender is
// the company's email route (Cài đặt › Thông báo), and nothing goes out before
// a person agreed to the exact text.

const (
	maxCustomerEmailSubject = 200
	maxCustomerEmailBody    = 5000
	// What one email of a route may be sent to.
	maxCustomerEmailRecipients = 10
	customerEmailSendTime      = 45 * time.Second
)

// customerEmail is an email as its approver reads it.
type customerEmail struct {
	CustomerMA string              `json:"customer_ma"`
	Customer   string              `json:"customer"`
	To         []string            `json:"to"`
	Subject    string              `json:"subject"`
	Body       string              `json:"body"`
	Files      []customerEmailFile `json:"files,omitempty"`
}

// customerEmailMailer sends through the company's email route.
func customerEmailMailer() agenttask.Mailer {
	if agentTaskToolbox.Mailer != nil {
		return agentTaskToolbox.Mailer
	}
	return agenttask.RouteMailer{DB: db.DB}
}

// customerEmailFrom is the address emails come from; notDone when the company
// has no route that can send.
func customerEmailFrom(ctx context.Context, tenantID string) (string, error) {
	mailer := customerEmailMailer()
	var from string
	err := mailer.Ready(ctx, tenantID)
	if route, ok := mailer.(interface {
		Sender(ctx context.Context, tenantID string) (string, error)
	}); ok && err == nil {
		from, err = route.Sender(ctx, tenantID)
	}
	if errors.Is(err, agenttask.ErrNoEmailRoute) || errors.Is(err, notifications.ErrEmailRouteUnusable) {
		return "", notDone("công ty chưa có kênh email nào đang bật để gửi. Nhờ quản trị viên bật ở Cài đặt › Thông báo.")
	}
	return from, err
}

// customerEmailAddresses reads the ERP's email field, which people fill with
// one address or several.
func customerEmailAddresses(raw string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' || r == '/' || unicode.IsSpace(r) }) {
		parsed, err := mail.ParseAddress(part)
		if err != nil || !strings.Contains(parsed.Address[strings.LastIndex(parsed.Address, "@")+1:], ".") {
			continue
		}
		if !slices.ContainsFunc(out, func(known string) bool { return strings.EqualFold(known, parsed.Address) }) {
			out = append(out, parsed.Address)
		}
	}
	return out
}

// customerEmailTo is where an email to the customer goes.
func customerEmailTo(customer models.CachedCustomer) ([]string, error) {
	to := customerEmailAddresses(customer.EMAIL)
	switch {
	case len(to) == 0:
		return nil, notDone("khách %s chưa có email hợp lệ trên Cloudify. Bổ sung email vào hồ sơ khách trên Cloudify, chạy lại tác vụ lưu khách hàng ERP rồi soạn lại.", proposalCustomerName(customer))
	case len(to) > maxCustomerEmailRecipients:
		return nil, notDone("khách %s có hơn %d email trên Cloudify; giữ lại những email cần dùng rồi soạn lại.", proposalCustomerName(customer), maxCustomerEmailRecipients)
	}
	return to, nil
}

// composeCustomerEmail checks what the AI wrote for a customer and signs it
// with the name of the person it is sent for.
func composeCustomerEmail(ctx context.Context, tenantID, userID, code, subject, body string) (customerEmail, error) {
	clean := func(s string) string {
		return strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", ""))
	}
	subject, body = strings.Join(strings.Fields(clean(subject)), " "), clean(body)
	if subject == "" || body == "" || utf8.RuneCountInString(subject) > maxCustomerEmailSubject || utf8.RuneCountInString(body) > maxCustomerEmailBody {
		return customerEmail{}, notDone("cần subject (tối đa %d ký tự) và body (tối đa %d ký tự).", maxCustomerEmailSubject, maxCustomerEmailBody)
	}
	customer, err := proposalCustomer(ctx, tenantID, code)
	if err != nil {
		return customerEmail{}, err
	}
	to, err := customerEmailTo(customer)
	if err != nil {
		return customerEmail{}, err
	}
	var user models.User
	if err := db.DB.WithContext(ctx).Select("id", "name").Where("id = ?", userID).Take(&user).Error; err != nil {
		return customerEmail{}, err
	}
	var tenant models.Tenant
	if err := db.DB.WithContext(ctx).Select("id", "name").Where("id = ?", tenantID).Take(&tenant).Error; err != nil {
		return customerEmail{}, err
	}
	sender := strings.TrimSpace(user.Name)
	if strings.Contains(sender, "@") { // an account named by its login
		sender = ""
	}
	return customerEmail{CustomerMA: customer.MA, Customer: proposalCustomerName(customer), To: to, Subject: subject,
		Body: engine.CustomerEmailText(tenantID, sender, strings.TrimSpace(tenant.Name), body)}, nil
}

// checkCustomerEmail makes sure an agreed email still goes where its approver
// read it would.
func checkCustomerEmail(ctx context.Context, tenantID string, e customerEmail) error {
	customer, err := proposalCustomer(ctx, tenantID, e.CustomerMA)
	if err != nil {
		return err
	}
	to, err := customerEmailTo(customer)
	if err != nil {
		return err
	}
	if !slices.Equal(to, e.To) {
		return notDone("email của khách trên Cloudify vừa đổi. Soạn lại để xem địa chỉ mới.")
	}
	_, err = customerEmailFrom(ctx, tenantID)
	return err
}

// sendCustomerEmail sends an agreed email once and says what became of it
// (models.WorkNoticeSent, Failed or Unconfirmed) and why.
func sendCustomerEmail(ctx context.Context, tenantID, userID string, e customerEmail, files []models.AgentTaskFile) (status, reason string) {
	// From here the outcome must be known and kept, also when the caller is
	// gone meanwhile.
	kept := context.WithoutCancel(ctx)
	sendCtx, cancel := context.WithTimeout(kept, customerEmailSendTime)
	defer cancel()
	err := customerEmailMailer().Send(sendCtx, tenantID, agenttask.Mail{To: e.To, Subject: e.Subject,
		HTML: `<div style="white-space:pre-wrap">` + html.EscapeString(e.Body) + "</div>", Files: files})
	switch {
	case err == nil:
		status = models.WorkNoticeSent
	case errors.Is(err, notifications.ErrEmailUnconfirmed):
		status, reason = models.WorkNoticeUnconfirmed, "Mất kết nối với máy chủ email giữa chừng."
	default:
		status, reason = models.WorkNoticeFailed, "Máy chủ email không nhận: "+dongNghiepShort(engine.UntrustedText(err.Error()), 300)
	}
	if err != nil {
		log.Printf("[customer-email] tenant %s, customer %s: %s: %v", tenantID, e.CustomerMA, status, err)
	}
	did := map[string]string{models.WorkNoticeSent: "Đã gửi mail", models.WorkNoticeFailed: "Chưa gửi được mail", models.WorkNoticeUnconfirmed: "Chưa rõ đã gửi được mail"}[status]
	detail := fmt.Sprintf("%s cho %s (%s): %s", did, e.Customer, strings.Join(e.To, ", "), e.Subject)
	switch {
	case len(e.Files) == 0:
	case e.Files[0].ID != "": // not everyone who reads the log may see the task
		detail += fmt.Sprintf(". Kèm %d file của việc giao", len(e.Files))
	default:
		detail += ". Kèm " + strings.Join(customerEmailLabels(e.Files), ", ")
	}
	var user models.User
	_ = db.DB.WithContext(kept).Select("id", "email").Where("id = ?", userID).Take(&user).Error
	db.LogActivity(tenantID, userID, user.Email, "customer_email.sent", "customer", leadingCustomerCode(e.CustomerMA),
		detail, reason, "")
	return status, reason
}

func (a assistantProposals) proposeCustomerEmail(ctx context.Context, t models.AgentTask, data []byte) (agenttask.Proposal, error) {
	var args struct {
		CustomerCode string   `json:"customer_code"`
		Subject      string   `json:"subject"`
		Body         string   `json:"body"`
		FileIDs      []string `json:"file_ids"`
	}
	if json.Unmarshal(data, &args) != nil {
		return agenttask.Proposal{}, notDone("tham số không hợp lệ.")
	}
	from, err := customerEmailFrom(ctx, t.TenantID)
	if err != nil {
		return agenttask.Proposal{}, err
	}
	e, err := composeCustomerEmail(ctx, t.TenantID, t.CreatedBy, args.CustomerCode, args.Subject, args.Body)
	if err != nil {
		return agenttask.Proposal{}, err
	}
	if e.Files, err = customerEmailTaskFiles(ctx, t, args.FileIDs); err != nil {
		return agenttask.Proposal{}, err
	}
	head := "Tới: " + strings.Join(e.To, ", ")
	if from != "" {
		head = "Từ: " + from + "\n" + head
	}
	head += "\nTiêu đề: " + e.Subject
	summary := fmt.Sprintf("Gửi mail \"%s\" cho %s", e.Subject, e.Customer)
	if len(e.Files) > 0 {
		head += "\nFile kèm:\n" + strings.Join(customerEmailFileLines(e.Files), "\n")
		summary += fmt.Sprintf(" kèm %d file", len(e.Files))
	}
	return agenttask.Proposal{Args: e, Summary: summary, Text: head + "\n\n" + e.Body}, nil
}

var errCustomerEmailUnsure = errors.New("chưa rõ mail đã gửi đi hay chưa. Kiểm tra hộp thư đã gửi hoặc hỏi khách trước khi gửi lại")

func (a assistantProposals) carryCustomerEmail(ctx context.Context, t models.AgentTask, data []byte) (string, error) {
	var e customerEmail
	if err := json.Unmarshal(data, &e); err != nil {
		return "", notStarted(t, err)
	}
	if err := checkCustomerEmail(ctx, t.TenantID, e); err != nil {
		return "", notStarted(t, err)
	}
	files, err := openCustomerEmailTaskFiles(ctx, t, e.Files)
	if err != nil {
		return "", notStarted(t, err)
	}
	switch status, reason := sendCustomerEmail(ctx, t.TenantID, t.CreatedBy, e, files); status {
	case models.WorkNoticeSent:
		return fmt.Sprintf("Đã gửi mail cho %s tới %s.", e.Customer, strings.Join(e.To, ", ")), nil
	case models.WorkNoticeFailed:
		return "", notDone("mail chưa được gửi. %s", reason)
	}
	return "", errCustomerEmailUnsure
}

// mayEmailCustomers asks the app's permission layer whether the person may
// have customers emailed for them.
func mayEmailCustomers(ctx context.Context, tenantID, userID string) (bool, error) {
	person, err := agentTaskPerson(ctx, tenantID, userID)
	return err == nil && len(agents.ToolsFor([]string{agents.ToolEmailCustomer}, person.may)) == 1, err
}
