package digest

import (
	"strings"
	"testing"
	"time"
)

func TestRenderPreservesItemTextAndKeepsFixedTextSafe(t *testing.T) {
	item := Item{BrokerName: "Example People Search", Kind: "manual step", URL: "https://example.com/opt-out?token=secret"}
	subject, body := Render([]Item{item}, 2, 3)
	if subject != "Eraser monthly: 1 sites need you" {
		t.Fatalf("subject = %q", subject)
	}
	if !strings.Contains(body, item.URL) {
		t.Errorf("body does not contain URL verbatim: %q", body)
	}
	fixedText := subject + "\nSites requiring your attention: 1\nAutomated this run: 2 confirmed, 3 submitted."
	for _, phrase := range ForbiddenPhrases {
		if strings.Contains(strings.ToLower(fixedText), strings.ToLower(phrase)) {
			t.Errorf("contains forbidden phrase %q", phrase)
		}
	}
}

func TestReportKeepsSitesAndStaysSafe(t *testing.T) {
	r := Report{
		Items: []Item{{BrokerName: "Acme", Kind: "link failed", URL: "https://acme.example/x", Since: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)}},
		Sites: []Site{
			{Name: "Spokeo", State: "listed", Who: "assist", RemovalURL: "https://www.spokeo.com/optout", ListingURL: "https://www.spokeo.com/p/1", New: true},
			{Name: "Whitepages", State: "manual", Who: "you", RemovalURL: "https://www.whitepages.com/suppression-requests"},
			{Name: "TruePeopleSearch", State: "requested", Since: time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)},
			{Name: "BeenVerified", State: "removed"},
			{Name: "Nuwber", State: "not_found"},
		},
		Confirmed: 1, Bounced: 4,
	}
	subject, body := RenderReport(r)
	if subject != "Eraser monthly: 3 sites need you (1 new)" {
		t.Errorf("subject = %q", subject)
	}
	for _, want := range []string{"https://www.spokeo.com/p/1", "Whitepages (not done yet, only you can do this one", "since Oct 1", "TruePeopleSearch (Nov 30)", "Gone and still gone: BeenVerified.", "Skipped 4 broker"} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "Nuwber") {
		t.Error("a clear site was listed")
	}
	// Fixed wording only: strip every URL before checking.
	var fixed []string
	for _, line := range strings.Split(subject+"\n"+body, "\n") {
		if !strings.Contains(line, "https://") {
			fixed = append(fixed, line)
		}
	}
	for _, phrase := range ForbiddenPhrases {
		if strings.Contains(strings.ToLower(strings.Join(fixed, "\n")), strings.ToLower(phrase)) {
			t.Errorf("contains forbidden phrase %q", phrase)
		}
	}
}
