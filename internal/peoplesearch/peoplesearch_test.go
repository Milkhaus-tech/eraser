package peoplesearch

import (
	"os"
	"strings"
	"testing"
)

var testSite = Site{
	ID: "example", Name: "Example", Domains: []string{"example-people.com"},
	RemovalURL: "https://www.example-people.com/removal", ListingPath: "/person/",
	Method: MethodForm, Who: WhoAssist,
}

var testMatcher = Matcher{First: "Jane", Last: "Roe", Places: []string{"Springfield", "OR", "Salem"}}

func TestRender(t *testing.T) {
	p := Person{FirstName: "Jane", LastName: "Roe", City: "San Jose", State: "ca"}
	cases := map[string]string{
		"https://x.com/results?name={first}%20{last}&citystatezip={city}%2C%20{state}": "https://x.com/results?name=Jane%20Roe&citystatezip=San+Jose%2C%20CA",
		"https://x.com/name/{first_l}-{last_l}_{city_dash_l}-{state_l}":                "https://x.com/name/jane-roe_san-jose-ca",
		"https://x.com/{first}-{last}/{state_name}/{city_dash}":                        "https://x.com/Jane-Roe/California/San-Jose",
	}
	for tmpl, want := range cases {
		got, err := Render(tmpl, p)
		if err != nil || got != want {
			t.Errorf("Render(%q) = %q, %v; want %q", tmpl, got, err, want)
		}
	}
	if _, err := Render("https://x.com/{bogus}", p); err == nil {
		t.Error("unknown placeholder accepted")
	}
	if _, err := Render("https://x.com/{city}", Person{FirstName: "a", LastName: "b"}); err == nil {
		t.Error("template needing a place rendered without one")
	}
	got, _ := Render("https://x.com/{first}", Person{FirstName: "Jo/../admin", LastName: "x"})
	if strings.Contains(got, "/../") {
		t.Errorf("name escaped the path: %q", got)
	}
}

func TestParseLocation(t *testing.T) {
	city, state, err := ParseLocation(" Springfield , or ")
	if err != nil || city != "Springfield" || state != "OR" {
		t.Fatalf("got %q %q %v", city, state, err)
	}
	for _, bad := range []string{"Springfield", "Springfield, Oregon", ", OR"} {
		if _, _, err := ParseLocation(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func page(body string) Page {
	return Page{LandedURL: "https://www.example-people.com/results?name=Jane+Roe", Title: "Results", HTML: body}
}

func TestClassifyListed(t *testing.T) {
	html := `<html><body><script>var jane = "roe";</script>
	<div class="card"><a href="/person/abc123">Jane A Roe</a><span>Age 30s</span><span>Springfield, OR</span></div>
	<div class="card"><a href="/person/zzz">Jane Roe</a><span>Boston, MA</span></div>
	<a href="https://evil.example.net/person/1">Jane Roe Springfield</a></body></html>`
	r := Classify(testSite, page(html), testMatcher)
	if r.State != StateListed {
		t.Fatalf("state = %s (%s)", r.State, r.Reason)
	}
	if len(r.Listings) != 1 || r.Listings[0] != "https://www.example-people.com/person/abc123" {
		t.Errorf("listings = %v", r.Listings)
	}
	if len(r.Possible) != 1 || !strings.HasSuffix(r.Possible[0], "/person/zzz") {
		t.Errorf("possible = %v", r.Possible)
	}
}

func TestClassifyNameOnly(t *testing.T) {
	r := Classify(testSite, page(`<a href="/person/q">Jane Roe</a> Boston, MA`), testMatcher)
	if r.State != StatePossible || len(r.Listings) != 0 {
		t.Fatalf("got %+v", r)
	}
}

func TestClassifyWholeWords(t *testing.T) {
	// "Janet Monroe" must not count as Jane Roe.
	r := Classify(testSite, page(`<a href="/person/q">Janet Monroe</a> Springfield OR. No results for your exact search.`), testMatcher)
	if r.State != StateNotFound {
		t.Fatalf("got %+v", r)
	}
}

func TestClassifyBlocked(t *testing.T) {
	p := page(`<html><body>Checking your browser before accessing</body></html>`)
	if r := Classify(testSite, p, testMatcher); r.State != StateBlocked {
		t.Errorf("bot wall: %+v", r)
	}
	p = page(`<a href="/person/abc">Jane Roe</a> Springfield`)
	p.CaptchaBlocking = true
	if r := Classify(testSite, p, testMatcher); r.State != StateBlocked {
		t.Errorf("captcha: %+v", r)
	}
	p = page("")
	p.Title = "Just a moment..."
	if r := Classify(testSite, p, testMatcher); r.State != StateBlocked {
		t.Errorf("title: %+v", r)
	}
}

func TestClassifyOffSite(t *testing.T) {
	p := page(`<a href="/person/abc">Jane Roe</a> Springfield`)
	p.LandedURL = "https://www.example-people.com.evil.net/results"
	if r := Classify(testSite, p, testMatcher); r.State != StateUnknown {
		t.Errorf("got %+v", r)
	}
}

func TestValidateRejectsForeignURLs(t *testing.T) {
	bad := `version: 1
sites:
  - id: x
    name: X
    domains: [x-people.com]
    removal_url: https://x-people.com.attacker.net/removal
    method: form
    who: assist
`
	if _, err := Parse([]byte(bad)); err == nil {
		t.Error("foreign removal_url accepted")
	}
	bad = strings.Replace(bad, "https://x-people.com.attacker.net/removal", "https://x-people.com/removal", 1)
	bad = strings.Replace(bad, "who: assist", "who: assist\n    sends: [phone]", 1)
	if _, err := Parse([]byte(bad)); err == nil {
		t.Error("unknown field accepted")
	}
}

// The shipped registry must load, and no site may be given more than it needs.
func TestShippedRegistry(t *testing.T) {
	data, err := os.ReadFile("../../data/people_search.yaml")
	if err != nil {
		t.Fatal(err)
	}
	r, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.ActiveSites()) < 20 {
		t.Errorf("only %d active sites", len(r.ActiveSites()))
	}
	p := Person{FirstName: "Jane", LastName: "Roe", City: "Portland", State: "OR"}
	for _, s := range r.Sites {
		if s.SearchURL != "" {
			u, err := Render(s.SearchURL, p)
			if err != nil {
				t.Errorf("%s: %v", s.ID, err)
			} else if !s.OwnsURL(u) {
				t.Errorf("%s: rendered search leaves the site: %s", s.ID, u)
			}
		}
		if s.Who == WhoAuto && s.Captcha {
			t.Errorf("%s: auto but has a captcha", s.ID)
		}
	}
	if s := r.Find("whitepages"); s == nil || s.Who != WhoYou {
		t.Error("whitepages should be the person's to do")
	}
}
