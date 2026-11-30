package history

import (
	"path/filepath"
	"testing"
	"time"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := NewStore(filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestFailedItemsStayUntilFinished(t *testing.T) {
	s := newTestStore(t)
	r := &BrokerResponse{BrokerID: "acme", BrokerName: "Acme", ResponseType: "confirmation_required",
		EmailFrom: "a@acme.com", EmailSubject: "confirm", ConfirmURL: "https://acme.com/c", ReceivedAt: time.Now()}
	if err := s.AddBrokerResponse(r); err != nil {
		t.Fatal(err)
	}
	all, _ := s.GetAllBrokerResponses()
	id := all[0].ID
	if err := s.SetBrokerResponseAction(id, "failed"); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkBrokerResponsesReported([]int64{id}); err != nil {
		t.Fatal(err)
	}
	open, err := s.GetOpenFailedActions(10)
	if err != nil || len(open) != 1 {
		t.Fatalf("reported item dropped: %v %v", open, err)
	}
	if err := s.ResolveBrokerResponse(id); err != nil {
		t.Fatal(err)
	}
	if open, _ := s.GetOpenFailedActions(10); len(open) != 0 {
		t.Fatalf("resolved item still open: %v", open)
	}
}

func TestNoteReportedMarksNewAndReturning(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()
	fresh, err := s.NoteReported([]string{"a", "b"}, now)
	if err != nil || !fresh["a"] || !fresh["b"] {
		t.Fatalf("first: %v %v", fresh, err)
	}
	fresh, _ = s.NoteReported([]string{"a"}, now.Add(time.Hour))
	if fresh["a"] {
		t.Fatal("a shown before but marked new")
	}
	// b left the report; when it comes back it is news again.
	fresh, _ = s.NoteReported([]string{"a", "b"}, now.Add(2*time.Hour))
	if fresh["a"] || !fresh["b"] {
		t.Fatalf("returning: %v", fresh)
	}
}

func TestBouncesAndSiteStatus(t *testing.T) {
	s := newTestStore(t)
	if err := s.RecordBounce("Privacy@Dead.example ", "dead", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordBounce("privacy@dead.example", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	b, _ := s.BouncedAddresses()
	if !b["privacy@dead.example"] || len(b) != 1 {
		t.Fatalf("bounced = %v", b)
	}
	st := SiteStatus{SiteID: "spokeo", SiteName: "Spokeo", State: "listed", ListingURL: "https://www.spokeo.com/p", ListedAt: time.Now()}
	if err := s.PutSiteStatus(st, "listed", ""); err != nil {
		t.Fatal(err)
	}
	st.State = "requested"
	st.RequestedAt = time.Now()
	if err := s.PutSiteStatus(st, "requested", "by hand"); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetSiteStatus("spokeo")
	if err != nil || got == nil || got.State != "requested" || got.ListingURL == "" || got.ListedAt.IsZero() || got.RequestedAt.IsZero() {
		t.Fatalf("got %+v %v", got, err)
	}
}
