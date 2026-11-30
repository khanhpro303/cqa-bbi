package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Internbot simulates what the chatbot would write. A draft turn's token
// carries Simulate: complaint_record then runs the same report building and
// the same decision model (customercases.Preview), writes nothing and alerts
// no one, and answers the bot as the real tool does. What it would have
// recorded is kept for the turn and shown in the supervisor group's draft.

const internbotSimulationTTL = 10 * time.Minute

// internbotSimulation is one write the bot would have made this turn.
type internbotSimulation struct {
	Kind         string `json:"kind"` // "complaint"
	Action       string `json:"action"`
	Type         string `json:"type"`
	Severity     string `json:"severity"`
	Title        string `json:"title"`
	CaseTitle    string `json:"case_title,omitempty"`
	CaseStatus   string `json:"case_status,omitempty"`
	Stream       string `json:"stream,omitempty"`
	CustomerCode string `json:"customer_code,omitempty"`
}

// previewComplaint is customercases.Preview; replaced in tests.
var previewComplaint = customercases.Preview

func internbotSimulationKey(turnID string) string {
	return "internbot-sim:" + turnID
}

// simulateComplaint answers complaint_record for an Internbot draft turn.
func simulateComplaint(ctx context.Context, p *engine.GroupPermissionContext, report customercases.Report) (gin.H, bool) {
	out, err := previewComplaint(ctx, report)
	if err != nil {
		log.Printf("[internbot] complaint preview failed for %s/%s: %v", report.SubjectType, report.SubjectID, err)
		return gin.H{"error": "complaint_unavailable", "message": "Chưa ghi nhận được lúc này. Hãy xin lỗi khách và nói em sẽ chuyển ngay cho nhân viên."}, true
	}
	sim := internbotSimulation{
		Kind: "complaint", Action: out.Action, Type: customercases.ValidType(report.Type),
		Severity: customercases.ValidSeverity(report.Severity), Title: strings.TrimSpace(report.Title),
		Stream: out.Stream, CustomerCode: report.CustomerCode,
	}
	if sim.Title == "" {
		sim.Title = strings.TrimSpace(report.Detail)
	}
	if out.Action != customercases.ActionCreated {
		sim.CaseTitle, sim.CaseStatus = customercases.StripRefs(out.Case.Title), out.Case.Status
	}
	if err := storeInternbotSimulation(ctx, p.ComplaintTurnID, sim); err != nil {
		log.Printf("[internbot] keep simulated write: %v", err)
		return gin.H{"error": "complaint_unavailable", "message": "Chưa giữ được kết quả giả lập. Hãy chuyển cho nhân viên xử lý."}, true
	}
	body := gin.H{"status": "success", "action": out.Action, "staff_notified": true}
	if p.GroupGuest || (p.PersonalZalo && p.ZaloGroupID != "") {
		body["action"] = "recorded"
		body["note"] = guestNote
	} else {
		body["case"] = customercases.ViewForBot(out.Case)
	}
	return body, false
}

func storeInternbotSimulation(ctx context.Context, turnID string, sim internbotSimulation) error {
	if db.RedisClient == nil || turnID == "" {
		return errors.New("Internbot simulation storage is unavailable")
	}
	data, err := json.Marshal(sim)
	if err != nil {
		return err
	}
	key := internbotSimulationKey(turnID)
	pipe := db.RedisClient.TxPipeline()
	pipe.RPush(ctx, key, data)
	pipe.Expire(ctx, key, internbotSimulationTTL)
	_, err = pipe.Exec(ctx)
	return err
}

// takeInternbotSimulations returns and forgets what the turn would have
// written.
func takeInternbotSimulations(ctx context.Context, turnID string) ([]internbotSimulation, error) {
	if db.RedisClient == nil || turnID == "" {
		return nil, errors.New("Internbot simulation storage is unavailable")
	}
	key := internbotSimulationKey(turnID)
	pipe := db.RedisClient.TxPipeline()
	values := pipe.LRange(ctx, key, 0, -1)
	pipe.Del(ctx, key)
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, err
	}
	var out []internbotSimulation
	for _, raw := range values.Val() {
		var sim internbotSimulation
		if json.Unmarshal([]byte(raw), &sim) == nil {
			out = append(out, sim)
		}
	}
	return out, nil
}

func internbotSeverityLabel(s string) string {
	switch s {
	case "high":
		return "mức cao"
	case "low":
		return "mức thấp"
	}
	return "mức vừa"
}

// formatInternbotSimulations is the {gia_lap} block of the draft frame: one
// line per write the bot would have made.
func formatInternbotSimulations(sims []internbotSimulation) string {
	lines := make([]string, 0, len(sims))
	for _, sim := range sims {
		if sim.Kind != "complaint" {
			continue
		}
		var what string
		switch sim.Action {
		case customercases.ActionFollowup:
			what = fmt.Sprintf("gộp vào vấn đề cũ %q (%s)", sim.CaseTitle, strings.ToLower(customercases.StatusLabel(sim.CaseStatus)))
		case customercases.ActionReopened:
			what = fmt.Sprintf("mở lại vấn đề đã xử lý %q", sim.CaseTitle)
		default:
			what = "vấn đề mới"
		}
		line := fmt.Sprintf("Giả lập ghi khiếu nại (chưa lưu): %s · %s · %s · %q",
			what, customercases.TypeLabel(sim.Type), internbotSeverityLabel(sim.Severity), sim.Title)
		if sim.Stream != "" {
			line += " · luồng " + sim.Stream
		}
		if sim.CustomerCode != "" {
			line += " · mã KH " + sim.CustomerCode
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}
