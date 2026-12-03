// SPDX-License-Identifier: AGPL-3.0-or-later

package mail

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Signal is what a synced message means for outreach, from its headers and words only (no
// model). Bounces and opt-outs feed the do-not-contact list; automatic replies are recorded but
// never count as the person replying.
type Signal int

const (
	Normal      Signal = iota
	Bounce             // delivery failed
	Unsubscribe        // the person asked not to be contacted again
	AutoReply          // out of office or another automatic response
)

var emailPattern = regexp.MustCompile("(?i)[a-z0-9.!#$%&'*+/=?^_`{|}~-]+@[a-z0-9.-]+\\.[a-z]{2,}")

// Addresses are the email addresses in text, lower-cased.
func Addresses(text string) []string {
	var out []string
	for _, m := range emailPattern.FindAllString(text, -1) {
		out = append(out, strings.ToLower(m))
	}
	return out
}

var optOut = regexp.MustCompile(`(?i)(^|[\s,.!，。！])(stop|unsubscribe|remove me|opt[ -]?out)([\s,.!，。！]|$)|退订|取消订阅|不要再(联系|发)|请勿再(联系|发)|别再(联系|发)|不再需要.*(邮件|联系)`)

// Classify reads a message's subject, sender and text (the preview will do, except that a
// bounce's failed addresses are in the full report). For a bounce it also answers the failed
// recipients.
func Classify(subject, from, body string) (Signal, []string) {
	s, f := strings.ToLower(subject), strings.ToLower(from)
	contains := func(text string, words ...string) bool {
		return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(text, w) })
	}
	bounceSender := contains(f, "mailer-daemon", "postmaster", "mail delivery", "mail-daemon")
	bounceSubject := contains(s, "undeliverable", "undelivered mail", "delivery status notification (failure)", "delivery has failed", "returned mail",
		"mail delivery failed", "failure notice", "退信", "无法投递", "投递失败", "邮件被退回")
	if bounceSender || bounceSubject {
		if failed := FailedRecipients(body); bounceSender || len(failed) > 0 {
			return Bounce, failed
		}
	}
	if contains(s, "automatic reply", "auto-reply", "autoreply", "auto reply", "out of office", "out of the office", "on vacation",
		"away from the office", "自动回复", "自动答复", "休假", "不在办公室") {
		return AutoReply, nil
	}
	// Opt-outs are short and say so near the start; quoted earlier mail is ignored.
	var head []string
	for _, l := range strings.Split(body, "\n") {
		if strings.HasPrefix(strings.TrimLeft(l, " \t"), ">") {
			continue
		}
		if strings.HasPrefix(l, "On ") || strings.Contains(l, "写道") || strings.HasPrefix(l, "-----") {
			break
		}
		head = append(head, l)
	}
	start := []rune(strings.Join(head, " "))
	text := strings.ToLower(string(start[:min(len(start), 300)]))
	if optOut.MatchString(text) || optOut.MatchString(s) && len([]rune(s)) < 40 {
		return Unsubscribe, nil
	}
	return Normal, nil
}

// FailedRecipients are the addresses a delivery status notification names as failed.
func FailedRecipients(text string) []string {
	var found []string
	for _, line := range strings.Split(text, "\n") {
		l := strings.ToLower(line)
		if strings.HasPrefix(l, "final-recipient:") || strings.HasPrefix(l, "original-recipient:") || strings.HasPrefix(l, "x-failed-recipients:") {
			for _, a := range Addresses(line) {
				if !slices.Contains(found, a) {
					found = append(found, a)
				}
			}
		}
	}
	return found
}

var (
	isoDate     = regexp.MustCompile(`(20\d\d)[-/.](\d{1,2})[-/.](\d{1,2})`)
	chineseDate = regexp.MustCompile(`(\d{1,2})\s*月\s*(\d{1,2})\s*[日号]`)
	englishDate = regexp.MustCompile(`\b(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*\.?\s+(\d{1,2})\b|\b(\d{1,2})\s+(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*\b`)
	months      = []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}
)

func date(y, m, d int) (time.Time, bool) {
	t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
	return t, t.Year() == y && int(t.Month()) == m && t.Day() == d
}

// ReturnDate is the return date an out-of-office reply mentions (2026-11-10, 11月10日, November
// 10, 10 Nov), relative to today; a month and day already past is next year's.
func ReturnDate(text string, today time.Time) (time.Time, bool) {
	atoi := func(s string) int { n, _ := strconv.Atoi(s); return n }
	if c := isoDate.FindStringSubmatch(text); c != nil {
		return date(atoi(c[1]), atoi(c[2]), atoi(c[3]))
	}
	today = time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	monthDay := func(m, d int) (time.Time, bool) {
		t, ok := date(today.Year(), m, d)
		if ok && t.Before(today) {
			return date(today.Year()+1, m, d)
		}
		return t, ok
	}
	if c := chineseDate.FindStringSubmatch(text); c != nil {
		return monthDay(atoi(c[1]), atoi(c[2]))
	}
	if c := englishDate.FindStringSubmatch(strings.ToLower(text)); c != nil {
		m, d := c[1], c[2]
		if m == "" {
			m, d = c[4], c[3]
		}
		return monthDay(slices.Index(months, m)+1, atoi(d))
	}
	return time.Time{}, false
}
