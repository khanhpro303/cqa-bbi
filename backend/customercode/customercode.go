// Package customercode reads ERP customer codes (mã KH) out of short texts such
// as a Zalo group name or a bank transfer memo. ERP codes often carry a label
// ("S052 - Đen Helmets"), while people write only the root ("S052"); the
// package matches on whole roots, so S052 never selects S0520.
package customercode

import (
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Fold lowercases, strips Vietnamese marks and turns every
// non-letter, non-digit into a single space.
func Fold(s string) string {
	return fold(s, false)
}

func fold(s string, preserveUnderscores bool) string {
	var b strings.Builder
	space := true
	for _, r := range norm.NFD.String(strings.ToLower(s)) {
		switch {
		case unicode.Is(unicode.Mn, r):
			continue
		case r == 'đ':
			r = 'd'
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) || (preserveUnderscores && r == '_') {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

// Compact is a code with only its letters and digits, lowercased.
func Compact(code string) string {
	return strings.ReplaceAll(Fold(code), " ", "")
}

// BranchStem recognizes an explicit identifier such as S062_1. The
// underscore keeps it distinct from the standalone ERP code S0621.
func BranchStem(word string) (string, bool) {
	stem, branch, ok := strings.Cut(word, "_")
	return stem, ok && isLetterDigitCode(stem) && IsDigits(branch)
}

func Words(s string) []string {
	var out []string
	for _, word := range strings.Fields(fold(s, true)) {
		if _, ok := BranchStem(word); ok {
			out = append(out, word)
		} else {
			out = append(out, strings.FieldsFunc(word, func(r rune) bool { return r == '_' })...)
		}
	}
	return out
}

// Usable: codes this short, or short numbers, would match by chance.
func Usable(compact string) bool {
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

// Aliases returns only code-shaped prefixes at the beginning of an
// ERP code. This lets an explicit stem such as S052 select S052 plus labelled
// variants such as "S052 - Phượt 4P", while keeping S0520 a different stem.
// Split codes such as KH-001 are indexed as KH001 as well.
func Aliases(words []string) []string {
	if len(words) == 0 {
		return nil
	}
	if stem, ok := BranchStem(words[0]); ok {
		return []string{stem, words[0]}
	}
	var aliases []string
	if isLetterDigitCode(words[0]) {
		aliases = append(aliases, words[0])
	}
	if len(words) > 1 && IsLetters(words[0]) && IsDigits(words[1]) && Usable(words[0]+words[1]) {
		aliases = append(aliases, words[0]+words[1])
	}
	return aliases
}

func isLetterDigitCode(s string) bool {
	if !Usable(s) {
		return false
	}
	seenDigit := false
	for _, r := range s {
		switch {
		case unicode.IsLetter(r) && !seenDigit:
		case unicode.IsDigit(r):
			seenDigit = true
		default:
			return false
		}
	}
	return seenDigit
}

func IsLetters(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsLetter(r) {
			return false
		}
	}
	return true
}

func IsDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// MatchText returns the indexes of the codes written in text, in the order of
// codes. A root selects every labelled variant of it, and an explicit branch
// such as S062_1 selects that branch only. Plain numbers are never taken for a
// code: memos and group names are full of amounts, phones and reference
// numbers.
func MatchText(text string, codes []string) []int {
	written := map[string]bool{}
	words := Words(text)
	for i, w := range words {
		if !IsDigits(w) {
			written[w] = true
		}
		// "KH 001" and "KH-001" are KH001.
		if i+1 < len(words) && IsLetters(w) && IsDigits(words[i+1]) {
			written[w+words[i+1]] = true
		}
	}
	var out []int
	for i, code := range codes {
		if slices.ContainsFunc(Aliases(Words(code)), func(alias string) bool { return written[alias] }) {
			out = append(out, i)
		}
	}
	return out
}
