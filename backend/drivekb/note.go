package drivekb

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/goccy/go-yaml"
	"golang.org/x/text/unicode/norm"

	"github.com/vietbui/chat-quality-agent/knowledge"
)

// AccessTagPrefix marks the tags that grant access ("quyen/kho-van"). Every
// other tag only describes the topic and never opens a note to anyone.
const AccessTagPrefix = "quyen/"

const (
	// frontMatterHead is how much of a changed note the hourly check reads
	// to see its tags.
	frontMatterHead = 16 << 10

	tagErrFrontMatter = "front_matter_invalid"
	tagErrAccessTag   = "access_tag_invalid"
)

// noteTags is what the front matter says. Err is set when the tags cannot
// be trusted; the note then has no access tag at all.
type noteTags struct {
	Title  string
	Access []string
	Topics []string
	Err    string
	// Status is how far the note is in the vault's own workflow ("archived").
	Status string
	// Departments matter in departmentsNote only.
	Departments []string
}

// splitFrontMatter separates the YAML block at the top of a note. closed is
// false when a block starts but does not end within data.
func splitFrontMatter(data []byte) (front, body []byte, closed bool) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	first, rest, _ := bytes.Cut(data, []byte("\n"))
	if strings.TrimRight(string(first), " \t\r") != "---" {
		return nil, data, true
	}
	for offset := 0; offset < len(rest); {
		line := rest[offset:]
		next := len(rest)
		if i := bytes.IndexByte(line, '\n'); i >= 0 {
			line = line[:i]
			next = offset + i + 1
		}
		if s := strings.TrimRight(string(line), " \t\r"); s == "---" || s == "..." {
			return rest[:offset], rest[next:], true
		}
		offset = next
	}
	return nil, nil, false
}

// parseTags reads title and tags the way Obsidian does: a list or a string
// separated by commas or spaces, each tag with or without "#".
func parseTags(front []byte) (out noteTags) {
	defer func() {
		// Notes are free text: a parser bug must not take the app down.
		if recover() != nil {
			out = noteTags{Err: tagErrFrontMatter}
		}
	}()
	var meta map[string]any
	if err := yaml.Unmarshal(front, &meta); err != nil {
		return noteTags{Err: tagErrFrontMatter}
	}
	if title, ok := meta["title"].(string); ok {
		out.Title = strings.TrimSpace(title)
	}
	if status, ok := meta["status"].(string); ok {
		out.Status = strings.TrimSpace(status)
	}
	out.Departments = departmentNames(meta[departmentsKey])
	var access, topics []string
	for key, value := range meta {
		if k := strings.ToLower(key); k != "tags" && k != "tag" {
			continue
		}
		var raw []string
		switch v := value.(type) {
		case nil:
		case []any:
			for _, item := range v {
				if item != nil {
					raw = append(raw, fmt.Sprint(item))
				}
			}
		default:
			raw = strings.FieldsFunc(fmt.Sprint(v), func(r rune) bool { return r == ',' || r == ' ' || r == '\n' })
		}
		for _, tag := range raw {
			tag = knowledge.NormalizeTag(strings.TrimPrefix(strings.TrimSpace(tag), "#"))
			name, isAccess := cutAccessPrefix(tag)
			if !isAccess {
				if tag != "" && utf8.RuneCountInString(tag) <= 100 && len(topics) < knowledge.MaxDocumentTags {
					topics = append(topics, tag)
				}
				continue
			}
			access = append(access, name)
			if name == "" {
				out.Err = tagErrAccessTag
			}
		}
	}
	// One unreadable access tag closes the note: guessing what the author
	// meant could open it to the wrong people.
	normalized, err := knowledge.NormalizeTags(access)
	if err != nil || len(normalized) > knowledge.MaxDocumentTags {
		out.Err = tagErrAccessTag
	}
	if out.Err == "" {
		out.Access = normalized
	}
	out.Topics = topics
	return out
}

func cutAccessPrefix(tag string) (string, bool) {
	for _, prefix := range []string{AccessTagPrefix, "quyền/"} {
		if name, ok := strings.CutPrefix(tag, prefix); ok {
			return name, true
		}
	}
	return "", false
}

// note is a parsed Markdown note.
type note struct {
	noteTags
	Body string
}

var (
	obsidianComment = regexp.MustCompile(`(?s)%%.*?%%`)
	htmlComment     = regexp.MustCompile(`(?s)<!--.*?-->`)
	manyBlankLines  = regexp.MustCompile(`\n{3,}`)
)

func parseNote(data []byte) note {
	front, body, closed := splitFrontMatter(data)
	if !closed {
		return note{noteTags: noteTags{Err: tagErrFrontMatter}}
	}
	n := note{}
	if front != nil {
		n.noteTags = parseTags(front)
	}
	// Some editors on macOS save "ế" as several characters. One spelling makes
	// every note findable.
	text := norm.NFC.String(strings.ToValidUTF8(string(body), ""))
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\x00", "").Replace(text)
	// Comments are hidden from readers in Obsidian, so the bot skips them.
	text = htmlComment.ReplaceAllString(obsidianComment.ReplaceAllString(text, ""), "")
	n.Body = strings.TrimSpace(manyBlankLines.ReplaceAllString(text, "\n\n"))
	return n
}

// passage is one chunk with the path of headings above it.
type passage struct {
	Heading string
	Content string
}

type section struct {
	path string
	text string
}

// splitPassages cuts a note at its headings. Short neighbouring sections
// share a passage; a long section is cut again at paragraphs.
func splitPassages(body string) []passage {
	var out []passage
	var packed passage
	size := 0
	flush := func() {
		if packed.Content != "" {
			out = append(out, packed)
		}
		packed, size = passage{}, 0
	}
	for _, s := range splitSections(body) {
		n := utf8.RuneCountInString(s.text)
		if n > knowledge.ChunkTargetChars+knowledge.ChunkOverlapChars {
			flush()
			for _, part := range knowledge.SplitChunks(s.text, knowledge.ChunkTargetChars, knowledge.ChunkOverlapChars) {
				out = append(out, passage{Heading: s.path, Content: part})
			}
			continue
		}
		if size > 0 && size+n > knowledge.ChunkTargetChars {
			flush()
		}
		if size == 0 {
			packed.Heading = s.path
			packed.Content = s.text
		} else {
			packed.Content += "\n\n" + s.text
		}
		size += n
	}
	flush()
	return out
}

var (
	headingLine = regexp.MustCompile(`^(#{1,6})[ \t]+(.+?)[ \t#]*$`)
	fenceLine   = regexp.MustCompile("^ {0,3}(```+|~~~+)")
)

func splitSections(body string) []section {
	var out []section
	var stack [6]string
	var lines []string
	path := ""
	flush := func() {
		if text := strings.TrimSpace(strings.Join(lines, "\n")); text != "" {
			out = append(out, section{path: path, text: text})
		}
		lines = nil
	}
	fence := ""
	for _, line := range strings.Split(body, "\n") {
		if m := fenceLine.FindStringSubmatch(line); m != nil {
			if fence == "" {
				fence = m[1]
			} else if strings.HasPrefix(m[1], fence) {
				fence = ""
			}
		}
		if m := headingLine.FindStringSubmatch(line); m != nil && fence == "" {
			flush()
			level := len(m[1])
			stack[level-1] = m[2]
			for i := level; i < len(stack); i++ {
				stack[i] = ""
			}
			var parts []string
			for _, h := range stack {
				if h != "" {
					parts = append(parts, h)
				}
			}
			path = truncateRunes(strings.Join(parts, " > "), 500)
		}
		lines = append(lines, line)
	}
	flush()
	return out
}

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// noteTitle is the front matter title, else the file name, which is how a
// note is called in Obsidian.
func noteTitle(n note, fileName string) string {
	title := n.Title
	if title == "" {
		title = fileName
		if strings.HasSuffix(strings.ToLower(title), ".md") {
			title = strings.TrimSpace(title[:len(title)-len(".md")])
		}
	}
	return truncateRunes(norm.NFC.String(title), 255)
}
