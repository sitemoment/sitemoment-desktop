// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import "testing"

func TestMXDPPeopleAndEventsAfter(t *testing.T) {
	st := open(t)
	site := boundSite(t, st, "example.com")
	other := boundSite(t, st, "other.com")
	people := []MXDPPerson{
		{ID: "b", UpdatedAt: 10, DisplayName: "B", Data: "{}"},
		{ID: "a", UpdatedAt: 10, DisplayName: "A", Data: "{}"},
		{ID: "c", UpdatedAt: 20, DisplayName: "C", Data: "{}"},
	}
	if err := st.PutMXDPPeople(ctx, site.ID, tb, people, "c1", 1); err != nil {
		t.Fatal(err)
	}
	if err := st.PutMXDPPeople(ctx, other.ID, tb, []MXDPPerson{{ID: "x", UpdatedAt: 5, Data: "{}"}}, "c1", 1); err != nil {
		t.Fatal(err)
	}
	ids := func(p []MXDPPerson) (out []string) {
		for _, x := range p {
			out = append(out, x.ID)
		}
		return
	}
	first, err := st.MXDPPeopleAfter(ctx, site.ID, 0, "", 2)
	if err != nil || len(first) != 2 || first[0].ID != "a" || first[1].ID != "b" {
		t.Fatalf("first page = %v, %v", ids(first), err)
	}
	last := first[len(first)-1]
	rest, err := st.MXDPPeopleAfter(ctx, site.ID, last.UpdatedAt, last.ID, 2)
	if err != nil || len(rest) != 1 || rest[0].ID != "c" {
		t.Fatalf("next page = %v, %v", ids(rest), err)
	}

	events := []MXDPEvent{{ID: "e1", PersonID: "a", Type: "signup", OccurredAt: 3, UpdatedAt: 3, Day: "2026-12-01", Data: "{}"}}
	if err := st.PutMXDPEvents(ctx, site.ID, tb, events, "c1", 1); err != nil {
		t.Fatal(err)
	}
	got, err := st.MXDPEventsAfter(ctx, site.ID, 0, "", 10)
	if err != nil || len(got) != 1 || got[0].PersonID != "a" || got[0].Type != "signup" {
		t.Fatalf("events = %+v, %v", got, err)
	}
	if got, _ := st.MXDPEventsAfter(ctx, site.ID, 3, "e1", 10); len(got) != 0 {
		t.Fatalf("events after the last = %+v", got)
	}
}
