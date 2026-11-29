package workers

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/knowledge"
)

const (
	advicePassageRunes = 575
	adviceWebsiteRunes = 2800
	advicePassageLimit = 16
	adviceBoldHeading  = 7 // Beyond Markdown's maximum of six heading levels.
)

var (
	adviceFeatureHeading = regexp.MustCompile(`\b(?:thong tin chi tiet|chi tiet san pham|dac diem|dac tinh|tinh nang|thong so|ky thuat|uu diem|thiet ke|chat lieu|cau tao|cong nghe|tieu chuan|chung nhan|features|specifications|materials|construction|certification)\b`)
	adviceOtherHeading   = regexp.MustCompile(`^(?:san pham (?:lien quan|tuong tu|hot|noi bat|ban chay)|co the ban quan tam|gioi thieu ve xuat xu|danh gia|binh luan|doi tac|cac chinh sach|chinh sach|lien he|ho tro truc tuyen|related products|you may also like|reviews|customer reviews|shipping policy)\b`)
	adviceStandardTerms  = regexp.MustCompile(`\b(?:en [0-9]{3,}|ece [0-9]{2,}|dot fmvss|level [0-9]|wr rating|ce certified)\b`)
	adviceFeatureTerms   = regexp.MustCompile(`\b(?:co cao|mat ca|got chan|ngon chan|phan quang|da bo|chong (?:tham|nuoc|truot|va dap|mai mon|tia uv|tray|uv|mo)|thoang khi|lot (?:bang|vai|thao roi)|thao lot khan cap|khang khuan|vat lieu|chat lieu|kinh am|khoa (?:lay|kinh)|day quai|khe (?:lay )?gio|thoat gio|chan gio cam|thong gio|pinlock|carbon|kpa|abs|polycarbonate|polyester|gore tex|bluetooth|intercom|touring urban|waterproof|reflective|breathable|impact protection|leather|ventilation|abrasion resistant)\b`)
	adviceNavigationLine = regexp.MustCompile(`^(?:[-*]\s+)?!?\[[^\]]*\]\(https?://[^\s)]+(?:\s+"[^"]*")?\)$`)
	adviceCatalogLine    = regexp.MustCompile(`^(?:color|size|sku|ma sku|mau sac|kich co|gia|gia ban|con hang|het hang)(?:\s*[|:]|$)`)
)

// productAdvicePassages selects source excerpts from across the stored page.
// Prefer specifications and concrete features and omit unrelated page sections.
func productAdvicePassages(source string) []string {
	type passage struct {
		text  string
		score int
	}
	var candidates []passage
	seen := make(map[string]bool)
	featureSection, headingDepth, ignoredHeadingDepth := false, 0, 0
	for line := range strings.SplitSeq(source, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || adviceNavigationLine.MatchString(line) || strings.Trim(line, "| :-") == "" {
			continue
		}
		title, depth := adviceSectionHeading(line)
		if depth != 0 {
			bold := depth == adviceBoldHeading
			if bold {
				depth = headingDepth + 1
			}
			heading := strings.Join(adviceTokens(title), " ")
			featureHeading := adviceFeatureHeading.MatchString(heading)
			if ignoredHeadingDepth > 0 && (bold || depth > ignoredHeadingDepth || (depth == ignoredHeadingDepth && !featureHeading)) {
				continue
			}
			if !bold {
				headingDepth = depth
			}
			ignoredHeadingDepth = 0
			if adviceOtherHeading.MatchString(heading) {
				ignoredHeadingDepth = depth
			}
			featureSection = featureHeading
			if ignoredHeadingDepth > 0 || (!adviceStandardTerms.MatchString(heading) && !adviceFeatureTerms.MatchString(heading)) {
				continue
			}
			line = title
		}
		if ignoredHeadingDepth > 0 || strings.Contains(line, "₫") || (!featureSection && adviceCatalogLine.MatchString(strings.TrimLeft(strings.ToLower(line), "| -*"))) {
			continue
		}
		// Compact spec rows and labelled feature bullets carry more evidence per
		// line than an introductory sentence. Retain the original wording.
		structured := strings.HasPrefix(line, "|") || strings.HasPrefix(line, "- **") || strings.HasPrefix(line, "* **")
		for _, chunk := range knowledge.SplitChunks(line, advicePassageRunes, 0) {
			chunk = engine.UntrustedText(chunk)
			if chunk == "" || seen[chunk] {
				continue
			}
			seen[chunk] = true
			normalized := strings.Join(adviceTokens(chunk), " ")
			score := 8*len(adviceStandardTerms.FindAllStringIndex(normalized, 2)) +
				3*len(adviceFeatureTerms.FindAllStringIndex(normalized, 4))
			if structured {
				score += 3
			} else if featureSection {
				score += 2
			}
			candidates = append(candidates, passage{chunk, score})
		}
	}

	slices.SortStableFunc(candidates, func(a, b passage) int { return b.score - a.score })
	remaining := adviceWebsiteRunes
	var selected []string
	for _, candidate := range candidates {
		if candidate.score == 0 && candidates[0].score > 0 {
			break
		}
		size := utf8.RuneCountInString(candidate.text)
		if size > remaining {
			continue
		}
		selected = append(selected, candidate.text)
		remaining -= size
		if len(selected) == advicePassageLimit {
			break
		}
	}
	return selected
}

// Firecrawl sometimes renders section titles as bold standalone lines
// instead of Markdown headings, including the start of related products.
func adviceSectionHeading(line string) (string, int) {
	if title := strings.TrimLeft(line, "#"); title != line && len(line)-len(title) <= 6 && strings.HasPrefix(title, " ") {
		return strings.TrimSpace(title), len(line) - len(title)
	}
	if strings.HasPrefix(line, "**") && strings.HasSuffix(line, "**") && strings.Count(line, "**") == 2 {
		title := strings.Trim(line, "*")
		normalized := strings.Join(adviceTokens(title), " ")
		if adviceFeatureHeading.MatchString(normalized) || adviceOtherHeading.MatchString(normalized) {
			return title, adviceBoldHeading
		}
	}
	return "", 0
}
