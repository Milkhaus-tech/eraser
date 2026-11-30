package template

import (
	"strings"
	"testing"

	"github.com/eraser-privacy/eraser/internal/broker"
	"github.com/eraser-privacy/eraser/internal/config"
)

func TestMinimizeKeepsOnlyWhatIsNeeded(t *testing.T) {
	p := config.Profile{
		FirstName: "Jane", LastName: "Roe", Email: "jane@example.com",
		Address: "1 Main St", City: "Springfield", State: "OR", ZipCode: "97000",
		Country: "US", Phone: "555-0100", DateOfBirth: "1990-01-01",
	}
	e, err := NewEngine()
	if err != nil {
		t.Fatal(err)
	}
	ad := broker.Broker{Name: "Ad Co", Category: "marketing"}
	msg, err := e.Render("generic", Minimize(p, ad, false), ad)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"1 Main St", "555-0100", "1990-01-01", "97000", "Springfield"} {
		if strings.Contains(msg.Body, secret) {
			t.Errorf("marketing request contains %q", secret)
		}
	}
	for _, need := range []string{"Jane Roe", "jane@example.com", "OR"} {
		if !strings.Contains(msg.Body, need) {
			t.Errorf("marketing request is missing %q", need)
		}
	}
	ps := broker.Broker{Name: "People Co", Category: "people-search"}
	if got := Minimize(p, ps, false); got.City != "Springfield" || got.Address != "" || got.Phone != "" {
		t.Errorf("people-search profile = %+v", got)
	}
	if got := Minimize(p, ad, true); got != p {
		t.Error("full profile was cut")
	}
}
