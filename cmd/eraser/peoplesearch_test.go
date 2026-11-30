package main

import (
	"errors"
	"testing"
	"time"

	"github.com/eraser-privacy/eraser/internal/config"
	"github.com/eraser-privacy/eraser/internal/history"
	"github.com/eraser-privacy/eraser/internal/peoplesearch"
)

var site = peoplesearch.Site{ID: "s", Name: "S", Domains: []string{"s.com"}, Method: peoplesearch.MethodForm, Who: peoplesearch.WhoAssist}

func TestAdvanceLifecycle(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	listed := peoplesearch.Result{State: peoplesearch.StateListed, Listings: []string{"https://s.com/p/1"}}
	clear := peoplesearch.Result{State: peoplesearch.StateNotFound}
	blocked := peoplesearch.Result{State: peoplesearch.StateBlocked}

	st, ev := advance(history.SiteStatus{}, site, listed, t0)
	if st.State != "listed" || ev != "listed" || st.ListingURL != "https://s.com/p/1" {
		t.Fatalf("first listing: %+v %s", st, ev)
	}
	// A blocked check keeps the listing open rather than calling it gone.
	st2, _ := advance(st, site, blocked, t0.Add(time.Hour))
	if st2.State != "listed" {
		t.Fatalf("blocked check changed state to %s", st2.State)
	}
	// Requested, still there inside the grace period: stays requested.
	st2.State, st2.RequestedAt = "requested", t0
	st3, ev := advance(st2, site, listed, t0.Add(7*24*time.Hour))
	if st3.State != "requested" {
		t.Fatalf("within grace: %s %s", st3.State, ev)
	}
	// Still there long after: back to listed, flagged.
	st4, ev := advance(st2, site, listed, t0.Add(30*24*time.Hour))
	if st4.State != "listed" || ev != "still listed after request" {
		t.Fatalf("after grace: %s %s", st4.State, ev)
	}
	// Gone: removed.
	st5, ev := advance(st2, site, clear, t0.Add(10*24*time.Hour))
	if st5.State != "removed" || ev != "removed" || st5.RemovedAt.IsZero() {
		t.Fatalf("removal: %+v %s", st5, ev)
	}
	// Back again: relisted.
	st6, ev := advance(st5, site, listed, t0.Add(60*24*time.Hour))
	if st6.State != "listed" || ev != "relisted" {
		t.Fatalf("relist: %s %s", st6.State, ev)
	}
	// Never listed and clear: clear, not removed.
	st7, _ := advance(history.SiteStatus{}, site, clear, t0)
	if st7.State != "not_found" {
		t.Fatalf("clear: %s", st7.State)
	}
}

func TestFieldsForSendsOnlyAllowed(t *testing.T) {
	p := config.Profile{FirstName: "Jane", LastName: "Roe", Email: "j@x.com", Address: "1 Main", City: "Springfield",
		State: "OR", ZipCode: "97000", Phone: "555", DateOfBirth: "1990"}
	s := site
	s.Sends = []peoplesearch.Field{peoplesearch.FieldListingURL, peoplesearch.FieldEmail}
	got := fieldsFor(s, p, "")
	if *got != (config.Profile{Email: "j@x.com"}) {
		t.Errorf("got %+v", got)
	}
	if got = fieldsFor(s, p, "j+eraser@x.com"); *got != (config.Profile{Email: "j+eraser@x.com"}) {
		t.Errorf("contact address not used: %+v", got)
	}
	s.Sends = []peoplesearch.Field{peoplesearch.FieldFullName, peoplesearch.FieldCity, peoplesearch.FieldState}
	got = fieldsFor(s, p, "j+eraser@x.com")
	if got.Address != "" || got.Phone != "" || got.DateOfBirth != "" || got.ZipCode != "" || got.Email != "" || got.City != "Springfield" {
		t.Errorf("got %+v", got)
	}
}

func TestErrorKindHidesText(t *testing.T) {
	err := errors.New("navigation failed: page said Jane Roe lives at 1 Main")
	if k := errorKind(err); k != "page did not load" {
		t.Errorf("kind = %q", k)
	}
}
