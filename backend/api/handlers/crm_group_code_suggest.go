package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/vietbui/chat-quality-agent/engine"
)

// Suggesting customer codes (mã KH) for personal Zalo groups from their
// names. A code written in the name, or a customer's full name, is matched
// by rule at no cost. The AI task (engine.PromptCRMGroupCustomerMatch) is
// asked only for the rest, with a short list of look-alike customers per
// group, several groups per call. Staff review every suggestion.

const (
	groupCodeSourceCode = "rule_code" // a customer code is written in the group name
	groupCodeSourceName = "rule_name" // a customer's full name is in the group name
	groupCodeSourceAI   = "ai"

	groupCodeConfidenceHigh   = "high"
	groupCodeConfidenceMedium = "medium"
	groupCodeConfidenceLow    = "low"

	// groupCodeAICandidates is how many look-alike customers each group shows the model.
	groupCodeAICandidates = 25
	// groupCodeAIBatch is how many groups go in one AI call.
	groupCodeAIBatch = 8
	// groupCodeAIWorkers is how many AI calls run at once.
	groupCodeAIWorkers = 3
	groupCodeAITimeout = 45 * time.Second
	// groupCodeMaxRuleCodes: a name matching more codes than this is noise.
	groupCodeMaxRuleCodes = 5
)

// groupCodeCustomer is one cached ERP customer.
type groupCodeCustomer struct {
	Code    string `gorm:"column:ma"`
	Name    string `gorm:"column:ho_va_ten"`
	Address string `gorm:"column:dia_chi"`
	Region  string `gorm:"column:region"`
}

type suggestedCustomer struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// groupCodeSuggestion is what the bulk screen shows for one group.
type groupCodeSuggestion struct {
	Customers  []suggestedCustomer `json:"customers"`
	Source     string              `json:"source"`
	Confidence string              `json:"confidence"`
	Reason     string              `json:"reason,omitempty"`
}

// groupCodeIndex finds customers by the words of a group name.
type groupCodeIndex struct {
	customers []groupCodeCustomer
	byCode    map[string][]int
	byName    map[string][]int
	byToken   map[string][]int
}

// foldGroupText lowercases, strips Vietnamese marks and turns every
// non-letter, non-digit into a single space.
func foldGroupText(s string) string {
	var b strings.Builder
	space := true
	for _, r := range norm.NFD.String(strings.ToLower(s)) {
		switch {
		case unicode.Is(unicode.Mn, r):
			continue
		case r == 'đ':
			r = 'd'
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

// compactCode is a code with only its letters and digits, lowercased.
func compactCode(code string) string {
	return strings.ReplaceAll(foldGroupText(code), " ", "")
}

// groupNameStopwords are words of group names that say nothing about the customer.
var groupNameStopwords = map[string]bool{
	"nhom": true, "zalo": true, "cskh": true, "cham": true, "soc": true, "khach": true, "hang": true,
	"kh": true, "shop": true, "cua": true, "va": true, "bbi": true, "group": true, "ho": true, "tro": true,
	"ban": true, "mua": true, "le": true, "si": true, "dai": true, "ly": true, "voi": true, "cty": true,
	"cong": true, "ty": true, "tnhh": true, "the": true, "and": true,
}

// businessPrefixes start many customer names without naming the customer.
var businessPrefixes = []string{"cong ty tnhh", "cong ty", "cty", "cua hang", "dai ly", "nha phan phoi", "npp", "ho kinh doanh", "hkd", "shop", "tiem"}

// stripBusinessPrefix drops a leading "cửa hàng", "đại lý"... from a folded name.
func stripBusinessPrefix(folded string) string {
	for _, p := range businessPrefixes {
		if rest, ok := strings.CutPrefix(folded, p+" "); ok {
			return rest
		}
	}
	return folded
}

func groupTokens(folded string) []string {
	var out []string
	for _, t := range strings.Fields(folded) {
		if len(t) >= 2 && !groupNameStopwords[t] {
			out = append(out, t)
		}
	}
	return out
}

// usableCode: codes this short, or short numbers, would match by chance.
func usableCode(compact string) bool {
	if len(compact) < 3 {
		return false
	}
	digits := true
	for _, r := range compact {
		if !unicode.IsDigit(r) {
			digits = false
			break
		}
	}
	return !digits || len(compact) >= 5
}

func newGroupCodeIndex(customers []groupCodeCustomer) *groupCodeIndex {
	idx := &groupCodeIndex{customers: customers, byCode: map[string][]int{}, byName: map[string][]int{}, byToken: map[string][]int{}}
	for i, c := range customers {
		code := compactCode(c.Code)
		if usableCode(code) {
			idx.byCode[code] = append(idx.byCode[code], i)
		}
		name := foldGroupText(c.Name)
		for _, key := range []string{name, stripBusinessPrefix(name)} {
			if len(strings.Fields(key)) >= 2 && len(key) >= 6 && !slices.Contains(idx.byName[key], i) {
				idx.byName[key] = append(idx.byName[key], i)
			}
		}
		seen := map[string]bool{}
		for _, t := range append(append(groupTokens(foldGroupText(c.Code)), groupTokens(name)...), groupTokens(foldGroupText(c.Address+" "+c.Region))...) {
			if !seen[t] {
				seen[t] = true
				idx.byToken[t] = append(idx.byToken[t], i)
			}
		}
		if code != "" && !seen[code] {
			idx.byToken[code] = append(idx.byToken[code], i)
		}
	}
	return idx
}

func (idx *groupCodeIndex) customersOf(indexes []int) []suggestedCustomer {
	out := make([]suggestedCustomer, 0, len(indexes))
	for _, i := range indexes {
		out = append(out, suggestedCustomer{Code: idx.customers[i].Code, Name: idx.customers[i].Name})
	}
	return out
}

// ruleMatch finds customer codes written in the group name ("S062 - LS22",
// "KH 001"), else a customer's full name in it. It returns nil when neither
// is found.
func (idx *groupCodeIndex) ruleMatch(groupName string) *groupCodeSuggestion {
	words := strings.Fields(foldGroupText(groupName))
	var found []int
	seen := map[int]bool{}
	add := func(key string) {
		for _, i := range idx.byCode[key] {
			if !seen[i] {
				seen[i] = true
				found = append(found, i)
			}
		}
	}
	for i, w := range words {
		add(w)
		if i+1 < len(words) {
			add(w + words[i+1])
		}
		if i+2 < len(words) {
			add(w + words[i+1] + words[i+2])
		}
	}
	if len(found) > 0 && len(found) <= groupCodeMaxRuleCodes {
		return &groupCodeSuggestion{Customers: idx.customersOf(found), Source: groupCodeSourceCode, Confidence: groupCodeConfidenceHigh}
	}
	padded := " " + strings.Join(words, " ") + " "
	found, seen = nil, map[int]bool{}
	for name, list := range idx.byName {
		if strings.Contains(padded, " "+name+" ") {
			for _, i := range list {
				if !seen[i] {
					seen[i] = true
					found = append(found, i)
				}
			}
		}
	}
	if len(found) > 0 && len(found) <= groupCodeMaxRuleCodes {
		sort.Ints(found)
		return &groupCodeSuggestion{Customers: idx.customersOf(found), Source: groupCodeSourceName, Confidence: groupCodeConfidenceMedium}
	}
	return nil
}

// lookalikes ranks customers sharing words with the group name, rarer words
// counting more. It returns at most limit customers.
func (idx *groupCodeIndex) lookalikes(groupName string, limit int) []int {
	scores := map[int]float64{}
	total := float64(len(idx.customers))
	seen := map[string]bool{}
	for _, t := range groupTokens(foldGroupText(groupName)) {
		if seen[t] {
			continue
		}
		seen[t] = true
		list := idx.byToken[t]
		if len(list) == 0 || float64(len(list)) > total/4+1 {
			continue // absent, or so common it tells nothing
		}
		weight := math.Log(1 + total/float64(len(list)))
		for _, i := range list {
			scores[i] += weight
		}
	}
	ranked := make([]int, 0, len(scores))
	for i := range scores {
		ranked = append(ranked, i)
	}
	sort.Slice(ranked, func(a, b int) bool {
		if scores[ranked[a]] != scores[ranked[b]] {
			return scores[ranked[a]] > scores[ranked[b]]
		}
		return ranked[a] < ranked[b]
	})
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}
	return ranked
}

// groupCodeAIRequest is one group to ask the model about.
type groupCodeAIRequest struct {
	Key  string
	Name string
}

// askGroupCodeModel sends the system prompt and input to the task model and
// returns its answer; replaced in tests.
var askGroupCodeModel = func(ctx context.Context, tenantID, system, input string) (string, error) {
	resolved, err := engine.ResolveTaskClient(tenantID, engine.PromptCRMGroupCustomerMatch)
	if err != nil {
		return "", err
	}
	callCtx, cancel := context.WithTimeout(ctx, groupCodeAITimeout)
	defer cancel()
	resp, err := resolved.Client.AnalyzeChat(callCtx, system, input)
	engine.RecordAITask(ctx, tenantID, engine.PromptCRMGroupCustomerMatch, resolved, resp, err)
	if err != nil {
		return "", err
	}
	return resp.Content, nil
}

type groupCodeAIAnswer struct {
	Groups []struct {
		So         int      `json:"so"`
		Codes      []string `json:"codes"`
		Confidence string   `json:"confidence"`
		Reason     string   `json:"reason"`
	} `json:"groups"`
}

// aiSuggest asks the model about groups, groupCodeAIBatch per call. A group
// with no look-alike customer is not sent. The result maps a group's key to
// its suggestion; a group the model found nothing for gets an empty one with
// the model's reason. errs counts failed calls.
func (idx *groupCodeIndex) aiSuggest(ctx context.Context, tenantID string, groups []groupCodeAIRequest) (map[string]groupCodeSuggestion, int, error) {
	out := map[string]groupCodeSuggestion{}
	type item struct {
		req        groupCodeAIRequest
		candidates []int
	}
	var items []item
	for _, g := range groups {
		candidates := idx.lookalikes(g.Name, groupCodeAICandidates)
		if len(candidates) == 0 {
			out[g.Key] = groupCodeSuggestion{Customers: []suggestedCustomer{}, Source: groupCodeSourceAI, Confidence: groupCodeConfidenceLow,
				Reason: "Không có khách nào có tên, mã hoặc địa chỉ giống tên nhóm."}
			continue
		}
		items = append(items, item{req: g, candidates: candidates})
	}
	system := engine.BuildTaskPrompt(tenantID, engine.PromptCRMGroupCustomerMatch, nil)
	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		failed  int
		lastErr error
	)
	sem := make(chan struct{}, groupCodeAIWorkers)
	for start := 0; start < len(items); start += groupCodeAIBatch {
		batch := items[start:min(start+groupCodeAIBatch, len(items))]
		wg.Add(1)
		sem <- struct{}{}
		go func(batch []item) {
			defer wg.Done()
			defer func() { <-sem }()
			var input strings.Builder
			for n, it := range batch {
				fmt.Fprintf(&input, "<nhom so=\"%d\">\nTên nhóm: %s\nKhách gần giống:\n", n+1, oneLine(it.req.Name, 255))
				for _, i := range it.candidates {
					c := idx.customers[i]
					fmt.Fprintf(&input, "- %s | %s | %s | %s\n", oneLine(c.Code, 100), oneLine(c.Name, 150), oneLine(c.Address, 150), oneLine(c.Region, 60))
				}
				input.WriteString("</nhom>\n")
			}
			content, err := askGroupCodeModel(ctx, tenantID, system, input.String())
			var answer groupCodeAIAnswer
			if err == nil {
				err = parseGroupCodeAnswer(content, &answer)
			}
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failed++
				lastErr = err
				return
			}
			for _, a := range answer.Groups {
				if a.So < 1 || a.So > len(batch) {
					continue
				}
				it := batch[a.So-1]
				allowed := map[string]int{}
				for _, i := range it.candidates {
					allowed[strings.ToLower(strings.TrimSpace(idx.customers[i].Code))] = i
				}
				var picked []int
				taken := map[int]bool{}
				for _, code := range a.Codes {
					if i, ok := allowed[strings.ToLower(strings.TrimSpace(code))]; ok && !taken[i] && len(picked) < groupCodeMaxRuleCodes {
						taken[i] = true
						picked = append(picked, i)
					}
				}
				confidence := a.Confidence
				if confidence != groupCodeConfidenceHigh && confidence != groupCodeConfidenceMedium {
					confidence = groupCodeConfidenceLow
				}
				out[it.req.Key] = groupCodeSuggestion{Customers: idx.customersOf(picked), Source: groupCodeSourceAI,
					Confidence: confidence, Reason: oneLine(a.Reason, 200)}
			}
		}(batch)
	}
	wg.Wait()
	return out, failed, lastErr
}

func parseGroupCodeAnswer(content string, answer *groupCodeAIAnswer) error {
	body := strings.TrimSpace(content)
	if i := strings.Index(body, "{"); i >= 0 {
		if j := strings.LastIndex(body, "}"); j > i {
			body = body[i : j+1]
		}
	}
	if err := json.Unmarshal([]byte(body), answer); err != nil {
		return fmt.Errorf("câu trả lời của AI không phải JSON: %w", err)
	}
	return nil
}

// oneLine keeps s on one line and at most limit runes.
func oneLine(s string, limit int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > limit {
		s = string(r[:limit]) + "…"
	}
	return s
}
