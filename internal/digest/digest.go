package digest

import (
	"fmt"
	"strings"
	"time"
)

// ForbiddenPhrases must never appear in the report's own wording, so the reply monitor and
// mail filters never mistake the report for a broker's reply.
var ForbiddenPhrases = []string{
	"Personal Data Removal Request",
	"removal of my personal information from your database",
	"CCPA", "do not sell", "data subject", "opt-out", "opt out",
	"deletion request", "privacy request", "data request", "deletion of data",
	"delete personal", "your deletion", "removal request",
}

// Item is one broker step that needs the person.
type Item struct {
	BrokerName string
	Kind       string
	URL        string
	New        bool      // first time in a report
	Since      time.Time // first reported, when known
}

// Site is one people-search site in the report.
type Site struct {
	Name       string
	State      string // listed, possible, manual, unchecked, requested, removed, blocked, unknown, not_found
	Who        string // auto, assist, you
	RemovalURL string
	ListingURL string
	Note       string
	Since      time.Time // listed since, or asked on
	New        bool
}

// Report is everything one monthly email covers.
type Report struct {
	Items     []Item
	Sites     []Site
	Confirmed int
	Submitted int
	Bounced   int // broker addresses skipped because they bounce
}

// Render builds the private monthly summary for broker items only.
func Render(items []Item, confirmed, submitted int) (subject, body string) {
	return RenderReport(Report{Items: items, Confirmed: confirmed, Submitted: submitted})
}

// NeedsYou splits sites into ones that need the person now and the rest.
func NeedsYou(s Site) bool {
	switch s.State {
	case "listed", "possible", "manual":
		return true
	}
	return false
}

// RenderReport builds the monthly summary.
func RenderReport(r Report) (subject, body string) {
	var act, waiting, unchecked, removed, unknown []Site
	for _, s := range r.Sites {
		switch {
		case NeedsYou(s):
			act = append(act, s)
		case s.State == "requested":
			waiting = append(waiting, s)
		case s.State == "removed":
			removed = append(removed, s)
		case s.State == "blocked" || s.State == "unknown":
			unknown = append(unknown, s)
		case s.State == "unchecked":
			unchecked = append(unchecked, s)
		}
	}
	total := len(r.Items) + len(act)
	fresh := 0
	for _, it := range r.Items {
		if it.New {
			fresh++
		}
	}
	for _, s := range act {
		if s.New {
			fresh++
		}
	}
	label := "Eraser monthly"
	if len(r.Items) == 0 && len(r.Sites) > 0 {
		label = "Eraser people-search"
	}
	subject = fmt.Sprintf("%s: %d sites need you", label, total)
	if fresh > 0 && fresh < total {
		subject += fmt.Sprintf(" (%d new)", fresh)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Sites requiring your attention: %d\n\n", total)

	if len(act) > 0 {
		b.WriteString("People-search sites showing you:\n")
		for _, s := range act {
			tag := siteTag(s)
			fmt.Fprintf(&b, "- %s (%s)\n", s.Name, tag)
			if s.ListingURL != "" {
				fmt.Fprintf(&b, "  Your listing: %s\n", s.ListingURL)
			}
			fmt.Fprintf(&b, "  Take it down: %s\n", s.RemovalURL)
			if s.Note != "" {
				fmt.Fprintf(&b, "  %s\n", s.Note)
			}
		}
		b.WriteString("When one is done, the next check confirms it is gone; nothing else to do.\n\n")
	}

	if len(r.Items) > 0 {
		if len(act) > 0 {
			b.WriteString("Other sites:\n")
		}
		for _, item := range r.Items {
			kind := item.Kind
			if item.New {
				kind += ", new"
			} else if !item.Since.IsZero() {
				kind += ", since " + item.Since.Format("Jan 2")
			}
			fmt.Fprintf(&b, "- %s (%s)\n  %s\n", item.BrokerName, kind, item.URL)
		}
		b.WriteString("\n")
	}

	if len(waiting) > 0 {
		b.WriteString("Taken down, waiting for the site to drop it: ")
		b.WriteString(joinSites(waiting, true))
		b.WriteString("\n")
	}
	if len(unknown) > 0 {
		b.WriteString("Could not be checked this month (bot wall or page change): ")
		b.WriteString(joinSites(unknown, false))
		b.WriteString("\n")
	}
	if len(removed) > 0 {
		b.WriteString("Gone and still gone: ")
		b.WriteString(joinSites(removed, false))
		b.WriteString("\n")
	}
	if len(unchecked) > 0 {
		b.WriteString("No automatic check for these; search your name on them twice a year: ")
		b.WriteString(joinSites(unchecked, false))
		b.WriteString("\n")
	}
	if len(waiting)+len(unknown)+len(removed)+len(unchecked) > 0 {
		b.WriteString("\n")
	}

	fmt.Fprintf(&b, "Automated this run: %d confirmed, %d submitted.\n", r.Confirmed, r.Submitted)
	if r.Bounced > 0 {
		fmt.Fprintf(&b, "Skipped %d broker addresses that bounce.\n", r.Bounced)
	}
	return subject, b.String()
}

func siteTag(s Site) string {
	var parts []string
	switch s.State {
	case "listed":
		parts = append(parts, "listed")
	case "possible":
		parts = append(parts, "your name is there; check it is you")
	case "manual":
		parts = append(parts, "not done yet")
	}
	if s.Who == "you" {
		parts = append(parts, "only you can do this one")
	} else {
		parts = append(parts, "has a CAPTCHA, about 2 minutes")
	}
	if s.New {
		parts = append(parts, "new")
	} else if !s.Since.IsZero() {
		parts = append(parts, "since "+s.Since.Format("Jan 2"))
	}
	return strings.Join(parts, ", ")
}

func joinSites(sites []Site, withDate bool) string {
	var names []string
	for _, s := range sites {
		n := s.Name
		if withDate && !s.Since.IsZero() {
			n += " (" + s.Since.Format("Jan 2") + ")"
		}
		names = append(names, n)
	}
	return strings.Join(names, ", ") + "."
}
