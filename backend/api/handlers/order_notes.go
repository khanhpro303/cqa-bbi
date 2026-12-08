package handlers

import (
	"fmt"
	"strings"
)

// Order notes (GHI_CHU) written by the chatbot order tools.
//
// Cloudify ignores the order-level GHI_CHU on create and on update, and saves
// each line's GHI_CHU. So the chatbot keeps an order's note on the first line
// (after the [CQA:xxxxxxxx] draft tag on its own orders), and the order-level
// note staff typed in Cloudify is read-only to it.

const (
	orderNoteAppend    = "append"
	orderNoteReplace   = "replace"
	orderNoteSeparator = " | "
	orderNoteMaxRunes  = 900
)

// orderNoteModeSchema is the JSON schema of the note_mode argument.
var orderNoteModeSchema = map[string]any{
	"type":        "string",
	"enum":        []string{orderNoteAppend, orderNoteReplace},
	"description": "append (mặc định): thêm note vào sau ghi chú đang có. replace: thay hẳn ghi chú cũ, chỉ dùng khi người dùng nói rõ muốn bỏ hoặc thay ghi chú cũ.",
}

// orderNoteMode checks the note_mode argument; empty means append.
func orderNoteMode(mode string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", orderNoteAppend:
		return orderNoteAppend, nil
	case orderNoteReplace:
		return orderNoteReplace, nil
	}
	return "", refuse("Cách ghi chú %q không hợp lệ (append hoặc replace).", mode)
}

// cloudifyText reads a text field of a Cloudify row. Cloudify sends an empty
// field as JSON false, which must not come back as the word "false".
func cloudifyText(row map[string]any, keys ...string) string {
	for _, key := range keys {
		switch v := row[key].(type) {
		case nil, bool:
			continue
		case string:
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		default:
			return strings.TrimSpace(fmt.Sprintf("%v", v))
		}
	}
	return ""
}

// mergeOrderNote applies a note change. Appending skips text the note already
// holds, and takes a resent note that starts with the old one as is.
func mergeOrderNote(current, note, mode string) string {
	current, note = strings.TrimSpace(current), strings.TrimSpace(note)
	switch {
	case mode == orderNoteReplace:
		current = note
	case note == "":
	case current == "", strings.HasPrefix(note, current):
		current = note
	case strings.Contains(current, note):
	default:
		// Keep the newest text when the joined note grows too long.
		current = lastRunes(current+orderNoteSeparator+note, orderNoteMaxRunes)
	}
	return truncateRunes(current, orderNoteMaxRunes)
}

func lastRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[len(r)-n:]))
}

// splitDraftTag splits "[CQA:xxxxxxxx] note" into the tag and the note.
func splitDraftTag(note string) (string, string) {
	note = strings.TrimSpace(note)
	if !strings.HasPrefix(note, "[CQA:") {
		return "", note
	}
	end := strings.Index(note, "]")
	if end < 0 {
		return "", note
	}
	return note[:end+1], strings.TrimSpace(note[end+1:])
}

func joinDraftTag(tag, note string) string {
	return strings.TrimSpace(tag + " " + note)
}

// lineNote is the note the chatbot edits: the first line's note without the
// draft tag. Cloudify saves line notes on create and update but ignores the
// order-level GHI_CHU on both (checked on the live ERP, 2026-12-06).
func lineNote(lines []orderLine) string {
	if len(lines) == 0 {
		return ""
	}
	_, note := splitDraftTag(lines[0].Note)
	return stripDebtHoldOrderNote(note)
}

// applyOrderNote writes a note change onto the first line, keeping its draft
// tag, and returns the note after the change.
func applyOrderNote(lines []orderLine, note, mode string) string {
	if len(lines) == 0 {
		return ""
	}
	tag, current := splitDraftTag(lines[0].Note)
	merged := mergeOrderNote(stripDebtHoldOrderNote(current), stripDebtHoldOrderNote(note), mode)
	lines[0].Note = joinDraftTag(tag, merged)
	if strings.Contains(current, debtHoldOrderNote) {
		lines[0].Note = joinDraftTag(lines[0].Note, debtHoldOrderNote)
	}
	return merged
}

// keepFirstLineNote moves the first line's note to the new first line when
// an edit removed the line that carried it, so the note and the draft tag
// stay on the order.
func keepFirstLineNote(before, after []orderLine) {
	if len(before) == 0 || len(after) == 0 || strings.EqualFold(before[0].SKU, after[0].SKU) {
		return
	}
	carried := strings.TrimSpace(before[0].Note)
	if carried == "" {
		return
	}
	for _, line := range after {
		if strings.EqualFold(line.SKU, before[0].SKU) {
			return
		}
	}
	own := strings.TrimSpace(after[0].Note)
	after[0].Note = carried
	if own != "" {
		after[0].Note += orderNoteSeparator + own
	}
}
