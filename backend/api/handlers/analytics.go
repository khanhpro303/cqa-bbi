package handlers

import (
	"cmp"
	"context"
	"errors"
	"log"
	"maps"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

// unknownSenderLabel renders a stable placeholder for senders we couldn't name
// (or who are flagged unverified), e.g. "Unknown (4821)" using the last 4 chars
// of the Zalo ID so different anonymous senders stay visually distinct on the
// chart. Falls back to a bare "Unknown" when no ID is available.
func unknownSenderLabel(senderExternalID string) string {
	id := senderExternalID
	if n := len(id); n > 4 {
		id = id[n-4:]
	}
	if id == "" {
		return "Unknown"
	}
	return "Unknown (" + id + ")"
}

// aiCostDimensions are the ways to split AI spend, by the name the API uses.
// Every call has a value on each of them, so the parts always add up to the
// total, whichever way it is split. When the page does not say how, a slice
// is split by the first one with more than one part.
var aiCostDimensions = []string{"area", "task", "employee", "agent", "channel", "model"}

// aiCostFilter is a slice of the spend. The chart and the log below it read
// the same one from the address, so they always tell of the same calls.
type aiCostFilter struct {
	tenantID, provider, source, segment string
	by                                  map[string]string
}

// aiCostFilterOf reads the slice from the query. A filter is there as soon as
// it is named: an empty value is the calls of no channel, no agent...
func aiCostFilterOf(c *gin.Context) (aiCostFilter, error) {
	f := aiCostFilter{tenantID: middleware.GetTenantID(c), provider: c.Query("provider"),
		source: c.DefaultQuery("source", "all"), segment: c.DefaultQuery("segment", "all"), by: map[string]string{}}
	if !slices.Contains([]string{"all", "job", "chatbot"}, f.source) {
		return f, errors.New("invalid source (job|chatbot|all)")
	}
	if !slices.Contains([]string{"all", "public", "private"}, f.segment) {
		return f, errors.New("invalid segment (public|private|all)")
	}
	for _, name := range aiCostDimensions {
		if value, ok := c.GetQuery(name); ok {
			f.by[name] = value
		}
	}
	return f, nil
}

// rows is every call of the slice, for any day.
func (f aiCostFilter) rows(database *gorm.DB) *gorm.DB {
	q := database.Model(&models.AIUsageLog{}).Where("tenant_id = ?", f.tenantID)
	if f.provider != "" {
		q = q.Where("provider = ?", f.provider)
	}
	if f.source != "all" && f.source != "" {
		q = q.Where("source = ?", f.source)
	}
	if f.segment != "all" && f.segment != "" {
		q = q.Where("agent_type = ?", f.segment)
	}
	for name, value := range f.by {
		switch column := map[string]string{"employee": "sender_external_id", "agent": "agent_key", "channel": "channel_id", "model": "model"}[name]; {
		case name == "area":
			q = whereAICostArea(q, value)
		case name == "task":
			q = q.Where(aiCostPurposeSQL([]string{value}), []string{value})
		case value == "":
			q = q.Where("COALESCE(" + column + ", '') = ''")
		case name == "employee":
			staff, err := loadAICostStaff(database, f.tenantID)
			if err != nil {
				_ = q.AddError(err)
				continue
			}
			q = staff.calls(q, value)
		default:
			// To the letter, as the parts are told apart (readAICost).
			q = q.Where("BINARY "+column+" = BINARY ?", value)
		}
	}
	return q
}

// aiCostStaff tells which member a sender in the log is: one has an ID per Zalo
// they chat with and one in the app, and is one person.
type aiCostStaff struct {
	// onChannel are the Zalos of staff as the channels number them, now.
	onChannel db.CompanyZalos
	// byZalo are the staff records of any time, for older calls.
	byZalo map[string]string
}

func loadAICostStaff(database *gorm.DB, tenantID string) (aiCostStaff, error) {
	zalos, err := db.LoadCompanyZalos(database, tenantID)
	if err != nil {
		return aiCostStaff{}, err
	}
	maps.DeleteFunc(zalos, func(_ db.ZaloPlace, userID string) bool { return userID == "" })
	var list []models.ZaloWhitelist
	if err := database.Select("zalo_user_id", "MAX(user_id) AS user_id").Where("tenant_id = ? AND user_id <> '' AND zalo_user_id <> ''", tenantID).
		Group("zalo_user_id").Find(&list).Error; err != nil {
		return aiCostStaff{}, err
	}
	staff := aiCostStaff{onChannel: zalos, byZalo: make(map[string]string, len(list))}
	for _, person := range list {
		staff.byZalo[person.ZaloUserID] = person.UserID
	}
	return staff, nil
}

// person is the member behind a sender, or the sender when it is none.
func (s aiCostStaff) person(channelID, sender string) string {
	return cmp.Or(s.onChannel[db.ZaloPlace{ChannelID: channelID, Number: sender}], s.byZalo[sender], sender)
}

// calls narrows the log to those of one person, as person tells them.
func (s aiCostStaff) calls(q *gorm.DB, person string) *gorm.DB {
	theirs := maps.Clone(s.onChannel)
	maps.DeleteFunc(theirs, func(_ db.ZaloPlace, userID string) bool { return userID != person })
	senders := []string{person}
	for sender, userID := range s.byZalo {
		if userID == person {
			senders = append(senders, sender)
		}
	}
	const place = "(COALESCE(channel_id, ''), sender_external_id)"
	return q.Where("("+place+" IN ? OR (sender_external_id IN ? AND "+place+" NOT IN ?))", theirs.Places(), senders, s.onChannel.Places())
}

// aiCostSum is what a group of calls came to.
type aiCostSum struct {
	TotalCost float64 `json:"total_cost"`
	// PreviousCost is the same slice in the days right before, up to the same
	// hour when the period is still running.
	PreviousCost float64 `json:"previous_cost"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	CallCount    int64   `json:"call_count"`
}

func (s *aiCostSum) add(other aiCostSum) {
	s.TotalCost += other.TotalCost
	s.PreviousCost += other.PreviousCost
	s.InputTokens += other.InputTokens
	s.OutputTokens += other.OutputTokens
	s.CallCount += other.CallCount
}

// aiCostRow is one part of the spend.
type aiCostRow struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// Hint picks the icon: the area of a task, the type of a channel, the
	// provider of a model.
	Hint string `json:"hint,omitempty"`
	// Avatar is the photo of a person, as the page draws any person.
	Avatar string `json:"avatar,omitempty"`
	aiCostSum
	columns []float64 // its spend in each column of the chart
}

// aiCostOthers is every part that is not listed, as one.
type aiCostOthers struct {
	Count int `json:"count"`
	aiCostSum
}

// aiCostPoint is one column of the chart: a day, or the days up to end_date.
type aiCostPoint struct {
	Date    string    `json:"date"`
	EndDate string    `json:"end_date"`
	Values  []float64 `json:"values"` // the first parts, in their order
	Others  float64   `json:"others"`
}

// aiCostPeriod is a period and the one it is held against.
type aiCostPeriod struct{ from, to, previousFrom, previousTo time.Time }

func newAICostPeriod(from, to, now time.Time, loc *time.Location) aiCostPeriod {
	days := 0
	for day := from.In(loc); day.Before(to); day = day.AddDate(0, 0, 1) {
		days++
	}
	end := to
	if now.Before(to) && now.After(from) {
		end = now
	}
	return aiCostPeriod{from, to, from.In(loc).AddDate(0, 0, -days).UTC(), end.In(loc).AddDate(0, 0, -days).UTC()}
}

// aiCostReading is the spend of a slice, split every way at once.
type aiCostReading struct {
	total aiCostSum
	parts map[string]map[string]*aiCostRow // by dimension and key
}

// aiCostQuery reads only what readAICost adds up. The hint keeps a very long
// period from holding the database.
const aiCostQuery = "/*+ MAX_EXECUTION_TIME(20000) */ created_at, COALESCE(source, ''), COALESCE(agent_type, ''), COALESCE(task, '')," +
	" COALESCE(sender_external_id, ''), COALESCE(sender_name, ''), COALESCE(agent_key, ''), COALESCE(channel_id, ''), COALESCE(provider, ''), COALESCE(model, '')," +
	" COALESCE(input_tokens, 0), COALESCE(output_tokens, 0), COALESCE(cost_usd, 0)"

// readAICost adds the calls of a slice up in one pass over the log. Finding
// the calls is what takes time, so one query per split would cost a multiple.
func readAICost(database *gorm.DB, f aiCostFilter, p aiCostPeriod, buckets []sepayCashflowBucket) (*aiCostReading, error) {
	staff, err := loadAICostStaff(database, f.tenantID)
	if err != nil {
		return nil, err
	}
	calls, err := f.rows(database).Where("created_at >= ? AND created_at < ?", p.previousFrom, p.to).Select(aiCostQuery).Rows()
	if err != nil {
		return nil, err
	}
	defer calls.Close()

	reading := &aiCostReading{parts: map[string]map[string]*aiCostRow{}}
	for _, name := range aiCostDimensions {
		reading.parts[name] = map[string]*aiCostRow{}
	}
	for calls.Next() {
		var at time.Time
		var source, agentType, task, sender, senderName, agent, channel, provider, model string
		call := aiCostSum{CallCount: 1}
		if err := calls.Scan(&at, &source, &agentType, &task, &sender, &senderName, &agent, &channel, &provider, &model,
			&call.InputTokens, &call.OutputTokens, &call.TotalCost); err != nil {
			return nil, err
		}
		if at.Before(p.from) {
			if !at.Before(p.previousTo) {
				continue
			}
			call = aiCostSum{PreviousCost: call.TotalCost}
		}
		column := sort.Search(len(buckets), func(i int) bool { return at.Before(buckets[i].End) })
		reading.total.add(call)
		purpose := aiCostPurposeOf(aiCostPurposeKey(source, agentType, task))
		// Its key on each of aiCostDimensions, and what else names or draws it.
		for i, part := range [...][2]string{{purpose.Area}, {purpose.Key}, {staff.person(channel, sender), senderName}, {agent}, {channel}, {model, provider}} {
			parts := reading.parts[aiCostDimensions[i]]
			row := parts[part[0]]
			if row == nil {
				row = &aiCostRow{Key: part[0], columns: make([]float64, len(buckets))}
				parts[part[0]] = row
			}
			row.Hint = max(row.Hint, part[1])
			row.add(call)
			if call.CallCount > 0 && column < len(buckets) {
				row.columns[column] += call.TotalCost
			}
		}
	}
	return reading, calls.Err()
}

// rows are the parts of the period on one dimension, the most expensive
// first. Names come later (nameAICostRows), for the parts that are shown.
func (r *aiCostReading) rows(by string) []aiCostRow {
	rows := make([]aiCostRow, 0, len(r.parts[by]))
	for _, part := range r.parts[by] {
		if part.CallCount > 0 { // else only in the days before
			rows = append(rows, *part)
		}
	}
	slices.SortFunc(rows, func(a, b aiCostRow) int {
		return cmp.Or(cmp.Compare(b.TotalCost, a.TotalCost), cmp.Compare(b.CallCount, a.CallCount), cmp.Compare(a.Key, b.Key))
	})
	return rows
}

// aiCostBuckets cuts the period into columns wide enough to read: days for a
// month or so, weeks from Monday for half a year, then months.
func aiCostBuckets(from, to time.Time, loc *time.Location) []sepayCashflowBucket {
	var days []time.Time
	for day := from.In(loc); day.Before(to); day = day.AddDate(0, 0, 1) {
		days = append(days, day)
	}
	var buckets []sepayCashflowBucket
	for i, day := range days {
		opens := i == 0 || len(days) <= 45 || (len(days) <= 190 && day.Weekday() == time.Monday) || (len(days) > 190 && day.Day() == 1)
		if opens {
			buckets = append(buckets, sepayCashflowBucket{Start: day.UTC(), Date: day.Format(time.DateOnly)})
		}
		last := &buckets[len(buckets)-1]
		last.End, last.EndDate = day.AddDate(0, 0, 1).UTC(), day.Format(time.DateOnly)
	}
	return buckets
}

// aiCostTrend is the spend over time: the first parts on their own, the rest
// as one.
func aiCostTrend(rows []aiCostRow, buckets []sepayCashflowBucket) []aiCostPoint {
	top := min(len(rows), aiCostTrendParts)
	points := make([]aiCostPoint, len(buckets))
	for i, bucket := range buckets {
		points[i] = aiCostPoint{Date: bucket.Date, EndDate: bucket.EndDate, Values: make([]float64, top)}
		for j, row := range rows {
			if j < top {
				points[i].Values[j] = row.columns[i]
			} else {
				points[i].Others += row.columns[i]
			}
		}
	}
	return points
}

// nameAICostRows gives the parts the names people know them by.
func nameAICostRows(ctx context.Context, database *gorm.DB, tenantID, by string, rows []aiCostRow) error {
	keys := make([]string, len(rows))
	for i, row := range rows {
		keys[i] = row.Key
	}
	switch by {
	case "area":
		for i := range rows {
			rows[i].Label, rows[i].Hint = cmp.Or(aiCostAreas[rows[i].Key], rows[i].Key), rows[i].Key
		}
	case "task":
		for i := range rows {
			purpose := aiCostPurposeOf(rows[i].Key)
			rows[i].Label, rows[i].Hint = purpose.Label, purpose.Area
		}
	case "model":
		for i := range rows {
			rows[i].Label = cmp.Or(rows[i].Key, "Không rõ model")
		}
	case "channel":
		var channels []models.Channel
		if err := database.Select("id", "name", "channel_type").Where("tenant_id = ? AND id IN ?", tenantID, keys).Find(&channels).Error; err != nil {
			return err
		}
		for i := range rows {
			rows[i].Label = "Kênh đã xóa"
			if rows[i].Key == "" {
				rows[i].Label = noChannelCostLabel
			}
			for _, channel := range channels {
				if channel.ID == rows[i].Key {
					rows[i].Label, rows[i].Hint = cmp.Or(channel.Name, "Kênh chưa đặt tên"), channel.ChannelType
				}
			}
		}
	case "agent":
		var list []models.AIAgent
		if err := database.Select("`key`", "name", "kind", "owner_user_id").Where("tenant_id = ? AND `key` IN ?", tenantID, keys).Find(&list).Error; err != nil {
			return err
		}
		var owners []string
		for _, agent := range list {
			if agent.Kind == agents.KindPersonal {
				owners = append(owners, agent.OwnerUserID)
			}
		}
		people := loadAgentTaskUserNames(ctx, owners)
		for i := range rows {
			switch rows[i].Key {
			case "":
				rows[i].Label = "Không qua agent"
				continue
			case agents.AppChatAgentKey:
				rows[i].Label = "Hỏi CQA (chat trong app)"
				continue
			}
			rows[i].Label = rows[i].Key // a deleted agent
			for _, agent := range list {
				if !strings.EqualFold(agent.Key, rows[i].Key) {
					continue
				}
				rows[i].Label = cmp.Or(agent.Name, agent.Key)
				if agent.Kind == agents.KindPersonal {
					// What a member calls their own assistant stays theirs.
					rows[i].Label = "Trợ lý riêng của " + cmp.Or(people[agent.OwnerUserID], "một nhân viên")
				}
			}
		}
	case "employee":
		// The key may come from an address: only members of this company have a
		// name here.
		var members []string
		if err := database.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id IN ?", tenantID, keys).Pluck("user_id", &members).Error; err != nil {
			return err
		}
		accounts := loadAgentTaskUserNames(ctx, members)
		var unnamed []string
		for i := range rows {
			// The name of the account, else the one in the log, which came as
			// the hint.
			rows[i].Label, rows[i].Hint = cmp.Or(accounts[rows[i].Key], rows[i].Hint), ""
			switch {
			case rows[i].Key == "":
				rows[i].Label = "Hệ thống tự chạy"
			case rows[i].Label == "":
				unnamed = append(unnamed, rows[i].Key)
			}
		}
		found := resolveEmployeeNames(tenantID, unnamed)
		for i := range rows {
			rows[i].Label = cmp.Or(rows[i].Label, found[rows[i].Key])
			// Old logs still carry Zalo's placeholder for a person it did not name.
			if rows[i].Label == "" || pkg.IsUnverifiedPlaceholder(rows[i].Label) {
				rows[i].Label = unknownSenderLabel(rows[i].Key)
			}
		}
	}
	return nil
}

// noChannelCostLabel names spend no channel caused.
const noChannelCostLabel = "Hệ thống / Job"

const (
	// aiCostTrendParts is how many parts the chart tells apart. More colors
	// than that cannot be told from each other.
	aiCostTrendParts = 5
	aiCostMaxRows    = 500
	aiCostMaxDays    = 5 * 366
)

// GetAICostAnalytics returns the AI spend of a period split one way, the same
// spend over time, and how else it can be split. A part the page opens comes
// back as a filter of the next call.
//
// GET /tenants/:tenantId/analytics/ai-cost
//
//	?group_by=area|task|employee|agent|channel|model  (default: the first that has more than one part)
//	&area= &task= &employee= &agent= &channel= &model=  (only the calls with this value)
//	&source=job|chatbot|all &segment=public|private|all &provider=
//	&from=YYYY-MM-DD&to=YYYY-MM-DD  (days of the company; default the last 28)
//	&limit=5  (rows; the rest are summed in "others") &trend=0 (leaves "points" out)
func GetAICostAnalytics(c *gin.Context) {
	filter, err := aiCostFilterOf(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	by := c.Query("group_by")
	if by != "" && !slices.Contains(aiCostDimensions, by) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid group_by (" + strings.Join(aiCostDimensions, "|") + ")"})
		return
	}
	limit, err := strconv.Atoi(c.DefaultQuery("limit", strconv.Itoa(aiCostTrendParts)))
	if err != nil || limit < 1 {
		limit = aiCostTrendParts
	}
	limit = min(limit, aiCostMaxRows)

	database, now := db.DB.WithContext(c.Request.Context()), time.Now()
	loc := dashboardLocation(database, filter.tenantID)
	fromDate, toDate := c.Query("from"), c.Query("to")
	if fromDate == "" && toDate == "" {
		fromDate = now.In(loc).AddDate(0, 0, -27).Format(time.DateOnly)
	}
	from, to, err := dashboardDateRange(now, fromDate, toDate, loc)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_date_range"})
		return
	}
	if to.Sub(from) > aiCostMaxDays*24*time.Hour {
		c.JSON(http.StatusBadRequest, gin.H{"error": "date_range_too_long"})
		return
	}
	period := newAICostPeriod(from, to, now, loc)
	failed := func(err error) {
		log.Printf("[ai-cost] tenant=%s: %v", filter.tenantID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "ai_cost_query_failed"})
	}

	var buckets []sepayCashflowBucket
	if c.Query("trend") != "0" {
		buckets = aiCostBuckets(from, to, loc)
	}
	reading, err := readAICost(database, filter, period, buckets)
	if err != nil {
		failed(err)
		return
	}
	splits, first := map[string]int{}, ""
	for _, name := range aiCostDimensions {
		splits[name] = len(reading.rows(name))
		if first == "" && splits[name] > 1 {
			first = name
		}
	}
	by = cmp.Or(by, first, aiCostDimensions[0])
	rows, others := reading.rows(by), aiCostOthers{}
	points := aiCostTrend(rows, buckets)
	for _, part := range rows[min(len(rows), limit):] {
		others.Count++
		others.add(part.aiCostSum)
	}
	rows = rows[:min(len(rows), limit)]
	if err := nameAICostRows(c.Request.Context(), database, filter.tenantID, by, rows); err != nil {
		failed(err)
		return
	}

	drawAICostPeople(database, filter.tenantID, by, rows)

	filters := []gin.H{}
	for _, name := range aiCostDimensions {
		value, ok := filter.by[name]
		if !ok {
			continue
		}
		chosen := []aiCostRow{{Key: value}}
		if part := reading.parts[name][value]; part != nil {
			chosen[0].Hint = part.Hint // a customer may have a name nowhere else
		}
		if err := nameAICostRows(c.Request.Context(), database, filter.tenantID, name, chosen); err != nil {
			failed(err)
			return
		}
		drawAICostPeople(database, filter.tenantID, name, chosen)
		filters = append(filters, gin.H{"by": name, "key": value, "label": chosen[0].Label, "hint": chosen[0].Hint, "avatar": chosen[0].Avatar})
	}
	rate, err := appExchangeRate(database, filter.tenantID)
	if err != nil {
		failed(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"group_by": by, "source": filter.source, "segment": filter.segment,
		"from": from.In(loc).Format(time.DateOnly), "to": to.In(loc).AddDate(0, 0, -1).Format(time.DateOnly),
		"splits": splits, "filters": filters, "total": reading.total, "rows": rows, "others": others, "points": points,
		"exchange_rate": rate,
	})
}

// resolveEmployeeNames maps Zalo user IDs to display names for the employee
// cost breakdown, covering both private NV (zalo_whitelist) and public GMF
// (zalo_customers) senders whose name wasn't cached on the usage log. Lookups
// are tenant-scoped and done in two small batched queries to avoid the row
// fan-out (and double-counted SUMs) that a SQL JOIN on per-channel whitelist
// rows would cause.
func resolveEmployeeNames(tenantID string, ids []string) map[string]string {
	out := make(map[string]string)
	if len(ids) == 0 {
		return out
	}

	type idName struct {
		ZaloUserID string `gorm:"column:zalo_user_id"`
		Name       string `gorm:"column:name"`
	}

	// Customers first; whitelist (employee) names override when both exist.
	var customers []idName
	db.DB.Model(&models.ZaloCustomer{}).
		Select("zalo_user_id, name").
		Where("tenant_id = ? AND zalo_user_id IN ? AND name <> ''", tenantID, ids).
		Scan(&customers)
	for _, c := range customers {
		out[c.ZaloUserID] = c.Name
	}

	var employees []idName
	db.DB.Model(&models.ZaloWhitelist{}).
		Select("zalo_user_id, name").
		Where("tenant_id = ? AND zalo_user_id IN ? AND name <> ''", tenantID, ids).
		Scan(&employees)
	for _, e := range employees {
		out[e.ZaloUserID] = e.Name
	}

	// Last resort: recover the cached display name from past messages for any id
	// still unresolved. This survives deletion of the zalo_customers/whitelist row
	// (messages are kept), so a removed customer still shows their name, not a raw
	// Zalo ID. Only queried for the leftover ids, so it stays off the hot path.
	var unresolved []string
	for _, id := range ids {
		if _, ok := out[id]; !ok {
			unresolved = append(unresolved, id)
		}
	}
	if len(unresolved) > 0 {
		type msgName struct {
			SenderExternalID string `gorm:"column:sender_external_id"`
			Name             string `gorm:"column:name"`
		}
		var msgs []msgName
		db.DB.Model(&models.Message{}).
			Select("sender_external_id, MAX(NULLIF(sender_name, '')) as name").
			Where("tenant_id = ? AND sender_external_id IN ?", tenantID, unresolved).
			Group("sender_external_id").
			Scan(&msgs)
		for _, m := range msgs {
			if m.Name != "" {
				out[m.SenderExternalID] = m.Name
			}
		}
	}

	return out
}
