package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/servicequality"
)

// The Service quality page, summed for the bot. The page loads the report in
// batches and adds them up in the browser (mergeReportBatches in
// ServiceQuality.vue, aggregateInsights in utils/service-quality.ts); this
// adds up the same batches the same way. testdata/insight_aggregate_parity.json
// in package servicequality holds both to the same counts.

const (
	appQualityMaxDays = 92
	appQualityWait    = 8 * time.Second
	appQualityTimeout = 3 * time.Minute
	appQualityFresh   = 5 * time.Minute
	appQualityTop     = 10
)

// insightTally counts conversations by what the AI analysis says of them.
type insightTally struct {
	eligible, stale, outside           int
	intents, products, feedback, leads map[string]*insightLine
}

type insightLine struct {
	Label string
	Count int
}

func newInsightTally() *insightTally {
	return &insightTally{intents: map[string]*insightLine{}, products: map[string]*insightLine{},
		feedback: map[string]*insightLine{}, leads: map[string]*insightLine{}}
}

// jsSpace is what trim and \s take as a space in the page's code.
func jsSpace(r rune) bool { return (unicode.IsSpace(r) && r != '\u0085') || r == '\ufeff' }

func insightTrim(value string) string { return strings.TrimFunc(value, jsSpace) }

func insightKey(value string) string {
	return strings.ToLower(strings.Join(strings.FieldsFunc(value, jsSpace), " "))
}

// messengerIntentNames are messengerIntentCodeLabels of the page.
var messengerIntentNames = map[string]string{
	"ask_price": "Hỏi giá", "price": "Hỏi giá/khuyến mãi", "order": "Đặt hàng/giao hàng", "advice": "Tư vấn sản phẩm",
	"check_stock": "Hỏi tồn kho", "stock": "Hỏi tồn kho", "warranty": "Bảo hành/đổi trả", "complaint": "Khiếu nại",
	"other": "Khác", "unknown": "Chưa xác định",
}

var aroundSlash = regexp.MustCompile(` ?/ ?`)

// add counts one conversation of the report, once per label. from is
// included, to is not.
func (t *insightTally) add(row servicequality.Row, from, to time.Time) {
	if len(row.Insight) == 0 || string(row.Insight) == "null" {
		return
	}
	if row.InsightStale {
		t.stale++
		return
	}
	if row.InsightAt == nil || row.InsightAt.Before(from) || !row.InsightAt.Before(to) {
		t.outside++
		return
	}
	t.eligible++

	// Older analyses hold other shapes: read field by field, item by item.
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(row.Insight, &fields)
	items := func(name string) (out []json.RawMessage) {
		_ = json.Unmarshal(fields[name], &out)
		return out
	}
	seen := map[*insightLine]bool{}
	count := func(lines map[string]*insightLine, key, label string) {
		if key == "" {
			return
		}
		line := lines[key]
		if line == nil {
			line = &insightLine{Label: label}
			lines[key] = line
		}
		if !seen[line] {
			seen[line] = true
			line.Count++
		}
	}
	for _, raw := range items("intents") {
		var intent string
		if json.Unmarshal(raw, &intent) != nil {
			continue
		}
		label, known := messengerIntentNames[insightKey(intent)]
		if !known {
			label = insightTrim(intent)
		}
		count(t.intents, aroundSlash.ReplaceAllString(insightKey(label), "/"), label)
	}
	for _, raw := range items("products") {
		var product struct{ Name, SKU string }
		if json.Unmarshal(raw, &product) != nil {
			continue
		}
		name, sku := insightTrim(product.Name), insightTrim(product.SKU)
		if sku != "" {
			count(t.products, "sku:"+insightKey(sku), name+" · "+sku)
		} else if name != "" {
			count(t.products, "name:"+insightKey(name), name)
		}
	}
	for _, raw := range items("feedback") {
		var feedback struct{ Category, Sentiment string }
		if json.Unmarshal(raw, &feedback) != nil || insightTrim(feedback.Category) == "" {
			continue
		}
		category, sentiment := insightTrim(feedback.Category), strings.ToLower(insightTrim(feedback.Sentiment))
		count(t.feedback, insightKey(category)+":"+sentiment, category+" · "+sentiment)
	}
	var lead struct{ Level string }
	if json.Unmarshal(fields["lead_quality"], &lead) == nil {
		count(t.leads, lead.Level, lead.Level)
	}
}

// topInsights lists the lines most first.
func topInsights(lines map[string]*insightLine, limit int) []insightLine {
	out := make([]insightLine, 0, len(lines))
	for _, line := range lines {
		out = append(out, *line)
	}
	slices.SortFunc(out, func(a, b insightLine) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Label, b.Label))
	})
	return out[:min(limit, len(out))]
}

// appQualityReport is the page's report for a range of days, added up.
type appQualityReport struct {
	at                                 time.Time
	pages                              []string
	conversations, unanalysed          int
	answered, onTime, waiting, overdue int
	resolved                           int
	answerSeconds, firstAnswerSeconds  []float64
	insights                           *insightTally
}

func (r *appQualityReport) add(batch *servicequality.Report) {
	r.answered += batch.Summary.Answered
	r.onTime += batch.Summary.OnTime
	r.waiting += batch.Summary.Waiting
	r.overdue += batch.Summary.Overdue
	r.resolved += batch.Summary.Resolved
	r.answerSeconds = append(r.answerSeconds, batch.AnswerSeconds...)
	r.firstAnswerSeconds = append(r.firstAnswerSeconds, batch.FirstAnswerSeconds...)
	for _, row := range batch.Rows {
		// A row without a turn in these days is only someone waiting now.
		if len(row.Turns) > 0 || row.TurnsDeferred {
			r.conversations++
			if len(row.Insight) == 0 || string(row.Insight) == "null" {
				r.unanalysed++
			}
		}
		r.insights.add(row, batch.From, batch.To)
	}
}

func buildAppQuality(ctx context.Context, database *gorm.DB, key appQualityKey) (*appQualityReport, error) {
	out := &appQualityReport{at: time.Now(), insights: newInsightTally()}
	for after := ""; ; {
		next := func() (*servicequality.Report, error) {
			return servicequality.BuildPage(ctx, database, key.tenantID, key.channelID, out.at, key.from, key.to, key.policy, after)
		}
		batch, err := next()
		// The page's reports hold the slots; each try waits a few seconds for one.
		busy := errors.Is(err, servicequality.ErrReportBusy)
		for errors.Is(err, servicequality.ErrReportBusy) && ctx.Err() == nil {
			batch, err = next()
		}
		if busy && ctx.Err() != nil {
			return nil, servicequality.ErrReportBusy
		}
		if err != nil {
			return nil, err
		}
		if after == "" {
			for _, page := range batch.Pages {
				out.pages = append(out.pages, page.Name)
			}
		}
		out.add(batch)
		if after = batch.NextCursor; after == "" {
			break
		}
	}
	slices.Sort(out.answerSeconds)
	slices.Sort(out.firstAnswerSeconds)
	return out, nil
}

// appQualityKey names one report: the same question is worked out once.
type appQualityKey struct {
	tenantID, channelID string
	from, to            time.Time
	policy              servicequality.Policy
}

type appQualityRun struct {
	done   chan struct{}
	ended  time.Time // zero while it runs
	report *appQualityReport
	err    error
}

var errAppQualityBusy = refuseAppRead("busy", "App đang tổng hợp Chất lượng CSKH cho một câu hỏi khác. Vui lòng hỏi lại sau khoảng một phút.")

// appQualityRuns works out one report at a time and keeps it a few minutes. A
// month of a busy Page takes longer than a chat waits, so the work goes on
// after the turn that asked and the next question finds it done.
type appQualityRuns struct {
	mu    sync.Mutex
	byKey map[appQualityKey]*appQualityRun
	build func(context.Context, appQualityKey) (*appQualityReport, error)
}

var appQuality = &appQualityRuns{byKey: map[appQualityKey]*appQualityRun{},
	build: func(ctx context.Context, key appQualityKey) (*appQualityReport, error) {
		return buildAppQuality(ctx, db.DB, key)
	}}

func (r *appQualityRuns) start(ctx context.Context, key appQualityKey) (*appQualityRun, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	running := false
	for k, run := range r.byKey {
		if run.ended.IsZero() {
			running = true
		} else if time.Since(run.ended) > appQualityFresh {
			delete(r.byKey, k)
		}
	}
	if run := r.byKey[key]; run != nil {
		return run, nil
	}
	if running {
		return nil, errAppQualityBusy
	}
	run := &appQualityRun{done: make(chan struct{})}
	r.byKey[key] = run
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), appQualityTimeout)
		defer cancel()
		var report *appQualityReport
		err := errors.New("stopped")
		defer func() {
			if cause := recover(); cause != nil {
				err = fmt.Errorf("panic: %v", cause)
			}
			if err != nil {
				log.Printf("[app-read] tenant %s: service quality: %v", key.tenantID, err)
			}
			r.mu.Lock()
			run.report, run.err, run.ended = report, err, time.Now()
			r.mu.Unlock()
			close(run.done)
		}()
		report, err = r.build(ctx, key)
	}()
	return run, nil
}

// report waits a little for the report; nil while it is still being worked out.
func (r *appQualityRuns) report(ctx context.Context, key appQualityKey, wait time.Duration) (*appQualityReport, error) {
	run, err := r.start(ctx, key)
	if err != nil {
		return nil, err
	}
	select {
	case <-run.done:
	case <-time.After(wait):
		return nil, nil
	case <-ctx.Done():
		return nil, nil
	}
	if run.err != nil {
		// Told once; the next question tries again.
		r.mu.Lock()
		if r.byKey[key] == run {
			delete(r.byKey, key)
		}
		r.mu.Unlock()
	}
	if errors.Is(run.err, servicequality.ErrReportBusy) {
		return nil, errAppQualityBusy
	}
	return run.report, run.err
}

var (
	leadLevelNames = labels(map[string]string{"converted": "Đã chuyển đổi", "high": "Tiềm năng cao", "medium": "Tiềm năng vừa",
		"low": "Tiềm năng thấp", "spam": "Spam", "unknown": "Chưa rõ"})
	sentimentNames = labels(map[string]string{"positive": "Tích cực", "neutral": "Trung lập", "negative": "Tiêu cực",
		"mixed": "Trái chiều", "unknown": "Chưa rõ"})
)

func readServiceQuality(ctx context.Context, in appReadInput) (gin.H, error) {
	policy, err := servicequality.LoadPolicy(in.db(ctx), in.tenantID)
	if err != nil {
		return nil, err
	}
	loc, err := time.LoadLocation(policy.Timezone)
	if err != nil {
		return nil, err
	}
	window, err := in.window(loc, appQualityMaxDays)
	if err != nil {
		return nil, err
	}
	channel, err := in.channel(ctx, "facebook")
	if err != nil {
		return nil, err
	}
	key := appQualityKey{tenantID: in.tenantID, from: window.from.UTC(), to: window.to.UTC(), policy: policy}
	scope := "Tất cả Fanpage"
	if channel != nil {
		key.channelID, scope = channel.ID, channel.Name
	}
	report, err := appQuality.report(ctx, key, appQualityWait)
	if err != nil {
		return nil, err
	}
	out := gin.H{"period": window.describe(in), "fanpage": scope}
	if report == nil {
		out["status"] = "calculating"
		out["message"] = "App đang tổng hợp, chưa có số nào. Nói người dùng hỏi lại sau khoảng một phút, không đoán số."
		return out, nil
	}
	if len(report.pages) == 0 {
		return nil, refuseAppRead("no_channel", "Công ty chưa kết nối Fanpage Facebook nào nên trang Chất lượng CSKH chưa có số liệu.")
	}
	return report.describe(out, policy, loc), nil
}

func (r *appQualityReport) describe(out gin.H, policy servicequality.Policy, loc *time.Location) gin.H {
	hours := policy.WorkStart + "–" + policy.WorkEnd
	if policy.AllDay {
		hours = "cả ngày"
	}
	out["calculated_at"] = localTime(&r.at, loc)
	if len(r.pages) > 1 {
		out["fanpages"] = r.pages[:min(20, len(r.pages))]
	}
	out["conversations_with_customer_messages"] = r.conversations
	replies := gin.H{"unit": "lượt khách nhắn được trả lời", "answered": r.answered, "on_time": r.onTime, "resolved_by_staff": r.resolved,
		"median_reply_time": appDuration(r.answerSeconds, 0.5), "slowest_tenth_reply_time_from": appDuration(r.answerSeconds, 0.9),
		"median_first_reply_time": appDuration(r.firstAnswerSeconds, 0.5),
		"target":                  fmt.Sprintf("trả lời trong %d phút, tính trong giờ trực %s", policy.TargetMinutes, hours)}
	if r.answered > 0 {
		replies["on_time_percent"] = math.Round(float64(r.onTime)*1000/float64(r.answered)) / 10
	}
	out["replies"] = replies
	out["waiting_now"] = gin.H{"unit": "hội thoại, tính tới calculated_at", "total": r.waiting + r.overdue, "not_overdue_yet": r.waiting, "overdue": r.overdue, "overdue_after_minutes": policy.OverdueMinutes}

	t := r.insights
	coverage := gin.H{"analysed": t.eligible, "not_analysed": r.unanalysed, "analysis_older_than_last_message": t.stale, "analysed_outside_period": t.outside}
	if t.eligible == 0 {
		out["ai_analysis"] = gin.H{"unit": "hội thoại", "coverage": coverage,
			"message": "Chưa có hội thoại nào được AI phân tích trong khoảng này, nên chưa có số khách tiềm năng. Đừng nói là 0."}
		return out
	}
	leads := []appReadCount{}
	for _, level := range []string{"converted", "high", "medium", "low", "spam", "unknown"} {
		line := appReadCount{Name: leadLevelNames(level)}
		if found := t.leads[level]; found != nil {
			line.Count = int64(found.Count)
		}
		leads = append(leads, line)
	}
	list := func(lines map[string]*insightLine, name func(string) string) []appReadCount {
		counts := []appReadCount{}
		for _, line := range topInsights(lines, appQualityTop) {
			counts = append(counts, appReadCount{name(line.Label), int64(line.Count)})
		}
		return counts
	}
	same := func(label string) string { return label }
	out["ai_analysis"] = gin.H{
		"unit": "hội thoại", "coverage": coverage, "customer_potential": leads,
		"intents": list(t.intents, same), "products_asked_ungrouped": list(t.products, same),
		"feedback": list(t.feedback, func(label string) string {
			category, sentiment, _ := strings.Cut(label, " · ")
			return category + " · " + sentimentNames(sentiment)
		}),
		"note": "Mỗi hội thoại chỉ giữ lần phân tích mới nhất, nên số của kỳ cũ giảm dần. Đừng so hai kỳ bằng các số này.",
	}
	return out
}

// appDuration writes the quantile of sorted seconds as the page does.
func appDuration(sorted []float64, quantile float64) string {
	if len(sorted) == 0 {
		return "chưa có"
	}
	total := int(math.Round(max(0, sorted[int(math.Ceil(quantile*float64(len(sorted))))-1])))
	switch hours, minutes, seconds := total/3600, total/60%60, total%60; {
	case total < 60:
		return fmt.Sprintf("%d giây", total)
	case hours == 0 && seconds == 0:
		return fmt.Sprintf("%d phút", minutes)
	case hours == 0:
		return fmt.Sprintf("%d phút %d giây", minutes, seconds)
	case minutes == 0:
		return fmt.Sprintf("%d giờ", hours)
	default:
		return fmt.Sprintf("%d giờ %d phút", hours, minutes)
	}
}
