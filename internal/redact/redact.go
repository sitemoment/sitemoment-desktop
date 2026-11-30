// SPDX-License-Identifier: AGPL-3.0-or-later
// Package redact contains the shared product-data privacy rules.
package redact

import (
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	emailPattern = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9\-]+(?:\.[A-Za-z0-9\-]+)*\.[A-Za-z]{2,}`)
	// phonePattern is a candidate phone number: digit groups joined by
	// single spaces or dashes, every group after the first at least 3
	// digits long (so dates and times like 2026-11-20 12:30 do not match).
	// maskPhones keeps only candidates of 7+ digits that stand alone.
	phonePattern = regexp.MustCompile(`\+?\d+(?:[ \-]\d{3,})*`)
)

// scrub masks e-mail addresses and phone-like numbers in s and caps it at
// n runes.
func Text(s string, n int) string {
	return Truncate(Phones(emailPattern.ReplaceAllString(s, "[邮箱已隐去]")), n)
}

// scrubStack masks e-mail addresses in a stack trace and caps it at n
// runes. The phone rule is left out: in stacks, runs of 7+ digits are
// column numbers of minified scripts (app.js:1:1234567), goroutine ids and
// the like, which the analysis needs, while phone numbers hardly occur.
func Stack(s string, n int) string {
	return Truncate(emailPattern.ReplaceAllString(s, "[邮箱已隐去]"), n)
}

// maskPhones replaces runs of 7 or more digits (an optional leading "+",
// single spaces or dashes between groups) with [号码已隐去]. A run glued to
// a letter, digit, "_", "." or "-word" on either side is part of something
// else (an id, a hex string, a decimal, a duration like 1500000ms) and is
// kept, and so is an 8-digit run that is a valid date (20261120). Shorter
// numbers (line numbers, status codes, short ids, durations) never match.
func Phones(s string) string {
	idx := phonePattern.FindAllStringIndex(s, -1)
	if idx == nil {
		return s
	}
	var b strings.Builder
	last := 0
	for _, m := range idx {
		start, end := m[0], m[1]
		run := s[start:end]
		digits := 0
		for _, r := range run {
			if r >= '0' && r <= '9' {
				digits++
			}
		}
		if digits < 7 || glued(s, start, end) || isDateDigits(run) {
			continue
		}
		b.WriteString(s[last:start])
		b.WriteString("[号码已隐去]")
		last = end
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func wordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

// glued reports whether s[start:end] is attached to a surrounding token.
func glued(s string, start, end int) bool {
	if start > 0 {
		c := s[start-1]
		if wordByte(c) || c == '.' || c == '+' {
			return true
		}
		if c == '-' && start > 1 && wordByte(s[start-2]) {
			return true
		}
	}
	if end < len(s) {
		c := s[end]
		if wordByte(c) {
			return true
		}
		if (c == '.' || c == ',') && end+1 < len(s) && s[end+1] >= '0' && s[end+1] <= '9' {
			return true
		}
	}
	return false
}

// isDateDigits reports whether run is exactly 8 digits forming a valid
// day YYYYMMDD of 1970–2099 (MXDP day numbers, dates in messages).
func isDateDigits(run string) bool {
	if len(run) != 8 || strings.ContainsAny(run, "+ -") {
		return false
	}
	t, err := time.Parse("20060102", run)
	return err == nil && t.Year() >= 1970 && t.Year() <= 2099
}

func Maskable(v string) bool {
	n := utf8.RuneCountInString(v)
	for _, r := range v {
		if r >= utf8.RuneSelf && unicode.IsLetter(r) {
			return n >= 2
		}
	}
	return n >= 3
}

func Truncate(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// Secrets removes conventional credentials even from free text and URLs.
var secrets = regexp.MustCompile(`(?i)(bearer\s+[^\s"<>]+|(?:api[_-]?key|access[_-]?token|refresh[_-]?token|token|password|secret|authorization)["']?\s*[=:]\s*["']?[^\s"'&<>]+|sk-[a-zA-Z0-9_-]{8,})`)

func Secrets(s string) string { return secrets.ReplaceAllString(s, "[密钥已隐去]") }

// SamplePath prefers the route template and strips concrete query/fragment data.
func SamplePath(route, groupRoute, path string) (string, string) {
	if route == "" {
		route = groupRoute
	}
	if route != "" {
		return Text(route, 200), ""
	}
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	return "", Text(path, 200)
}
