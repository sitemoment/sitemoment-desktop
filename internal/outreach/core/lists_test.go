// SPDX-License-Identifier: AGPL-3.0-or-later

package core

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func member(attrs map[string]any, events map[string][]int, stage string) Member {
	m := Member{Key: "m", Stage: stage, Attributes: attrs, Values: map[string]any{}}
	for kind, ago := range events {
		for _, days := range ago {
			m.Events = append(m.Events, Event{kind, time.Now().Add(-time.Duration(days) * 24 * time.Hour).UTC().Format(time.RFC3339)})
		}
	}
	return m
}

func roles(stage string) (Role, bool) {
	switch stage {
	case "Sent":
		return RoleWaiting, true
	case "Do not contact":
		return RoleSuppressed, true
	}
	return RoleOpen, true
}

func same(k string) string { return k }

func TestListFilters(t *testing.T) {
	spec, err := ParseList("free-exhausted", []byte(`
name = "Free credits used up, not paid"
source = "ts"
[[filters]]
field = "attr.plan"
op = "eq"
value = "free"
[[filters]]
field = "attr.credits_balance"
op = "lte"
value = 0
[[filters]]
field = "event.credits_exhausted"
op = "within_days"
value = 30
[[filters]]
field = "no_event.purchase"
op = "is"
[[filters]]
field = "role"
op = "in"
value = ["open"]
`))
	if err != nil {
		t.Fatal(err)
	}
	free := map[string]any{"plan": "free", "credits_balance": 0.0}
	candidates := []Member{
		member(free, map[string][]int{"credits_exhausted": {3}}, ""),
		member(map[string]any{"plan": "free", "credits_balance": "0"}, map[string][]int{"credits_exhausted": {90}}, ""),
		member(free, map[string][]int{"credits_exhausted": {3}, "purchase": {1}}, ""),
		member(map[string]any{"plan": "creator", "credits_balance": 0.0}, map[string][]int{"credits_exhausted": {3}}, ""),
		member(free, map[string][]int{"credits_exhausted": {3}}, "Sent"),
	}
	dnc := member(free, map[string][]int{"credits_exhausted": {3}}, "Do not contact")
	dnc.Role = RoleSuppressed
	suppressed := candidates[0]
	suppressed.Suppressed = true
	selected := spec.Select(append(candidates, dnc, suppressed), roles, same)
	if len(selected) != 1 || len(selected[0].Evidence) != 5 || !slices.ContainsFunc(selected[0].Evidence, func(e string) bool { return strings.Contains(e, "credits_exhausted") }) {
		t.Fatalf("selected %+v", selected)
	}
}

func TestListParseAndRoundTrip(t *testing.T) {
	if _, err := ParseList("x", []byte("name = \"x\"\n[[filters]]\nfield = \"password\"\nop = \"eq\"\n")); err == nil {
		t.Error("an unknown filter field parsed")
	}
	if _, err := ParseList("x", []byte("name = \" \"\n")); err == nil {
		t.Error("a list without a name parsed")
	}
	if _, err := ParseList("x", []byte("name = \"X\"\nchannel = \"fax\"\n")); err == nil {
		t.Error("a fax list parsed")
	}
	ws := &Workspace{Root: t.TempDir()}
	spec, err := ParseList("x", []byte("name = \"X\"\nchannel = \"wechat\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	days := int64(14)
	spec.Filters = append(spec.Filters, Filter{Field: "no_event.purchase", Op: "is"}, Filter{Field: "event_count.job_failed", Op: "gte", Value: 2.0, Days: &days})
	if err := ws.SaveList(spec); err != nil {
		t.Fatal(err)
	}
	lists, err := ws.Lists()
	if err != nil || len(lists) != 1 || lists[0].Channel != "wechat" || lists[0].ID != "x" || *lists[0].Filters[1].Days != 14 || lists[0].Filters[0].Value != nil {
		t.Fatalf("lists %+v, %v", lists, err)
	}
	if ValidListID("Bad Id") || !ValidListID("free-exhausted-2") {
		t.Error("ValidListID")
	}
	spec.ID = "Bad Id"
	if ws.SaveList(spec) == nil {
		t.Error("a bad id was saved")
	}
	if err := ws.DeleteList("x"); err != nil {
		t.Fatal(err)
	}
	if lists, _ := ws.Lists(); len(lists) != 0 {
		t.Errorf("after delete: %+v", lists)
	}
}

func TestListEventCountsAndDates(t *testing.T) {
	m := member(map[string]any{}, map[string][]int{"job_failed": {1, 5, 40}}, "")
	days := int64(14)
	recent := Filter{Field: "event_count.job_failed", Op: "gte", Value: 2.0, Days: &days}
	if reason, ok := recent.Check(m, roles, same); !ok || reason != "“job_failed” 2 times in the last 14 days" {
		t.Errorf("recent: %q %v", reason, ok)
	}
	three := int64(3)
	strict := recent
	strict.Days = &three
	if _, ok := strict.Check(m, roles, same); ok {
		t.Error("strict window matched")
	}
	if _, ok := (Filter{Field: "event_count.purchase", Op: "eq", Value: int64(0)}).Check(m, roles, same); !ok {
		t.Error("no purchases didn't match eq 0")
	}

	m.Values["Campaign"] = "Launch"
	never := Filter{Field: "last_contacted", Op: "never"}
	if _, ok := never.Check(m, roles, same); !ok {
		t.Error("never")
	}
	if _, ok := (Filter{Field: "contact.Campaign", Op: "eq", Value: "launch"}).Check(m, roles, same); !ok {
		t.Error("campaign eq is case-insensitive")
	}
	m.Values["Last contacted"] = time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339)
	if _, ok := never.Check(m, roles, same); ok {
		t.Error("never after contact")
	}
	if _, ok := (Filter{Field: "last_contacted", Op: "older_than_days", Value: 7.0}).Check(m, roles, same); ok {
		t.Error("older than 7 days")
	}
	if _, ok := (Filter{Field: "last_contacted", Op: "within_days", Value: 7.0}).Check(m, roles, same); !ok {
		t.Error("within 7 days")
	}
}
