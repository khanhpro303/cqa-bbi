package agents

import (
	"time"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/opsreport"
	"github.com/vietbui/chat-quality-agent/sepay"
)

const (
	SePayCashflowTool = "sepay_get_cashflow_report"
	SePayReportTool   = "sepay_render_report_png"
)

func SePayReportToolSpec(texts engine.ToolTexts) ai.ToolSpec {
	return ai.ToolSpec{
		Name:        SePayReportTool,
		Description: texts.Text(engine.PromptToolSePayReport, nil),
		Parameters:  map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
	}
}

func SePayPrompt(texts engine.ToolTexts, now time.Time) string {
	return "\n\n" + texts.Text(engine.PromptToolSePayGuide, nil) + "\nNgày hiện tại của báo cáo theo giờ Việt Nam: " + now.In(time.FixedZone("Asia/Ho_Chi_Minh", 7*60*60)).Format(time.DateOnly)
}

func RenderSePayReport(data sepay.CashflowReport) ([]byte, error) {
	rows := make([]opsreport.SePayReportRow, len(data.Rows))
	for i, row := range data.Rows {
		rows[i] = opsreport.SePayReportRow{Label: row.Label, Primary: row.Primary, Secondary: row.Secondary}
	}
	return opsreport.SePayChart(opsreport.SePayReport{
		Title: data.Title, Scope: data.Scope, Unit: data.Unit, PrimaryLabel: data.PrimaryLabel, SecondaryLabel: data.SecondaryLabel,
		Total: data.Total, SecondaryTotal: data.SecondaryTotal, Rows: rows, Omitted: data.Omitted,
	})
}
