package peoplesearch

import (
	"net/url"
	"strings"
	"unicode"

	"golang.org/x/net/html"
)

// State is what a check found on one site.
type State string

const (
	StateUnchecked State = "unchecked" // never checked
	StateListed    State = "listed"    // a profile with the name and a known city
	StatePossible  State = "possible"  // the name, but no known city near it
	StateNotFound  State = "not_found" // the site's search shows no match
	StateBlocked   State = "blocked"   // a CAPTCHA or bot wall stopped the check
	StateUnknown   State = "unknown"   // the page could not be read as either
	StateRequested State = "requested" // removal sent (or done by hand), waiting for a re-check
	StateRemoved   State = "removed"   // was listed, a later check found nothing
	StateManual    State = "manual"    // only the person can check and remove (phone, 2FA)
)

// Page is what the browser saw after loading a search URL.
type Page struct {
	LandedURL       string
	Title           string
	HTML            string
	CaptchaBlocking bool
}

// Result is the reading of one search page.
type Result struct {
	State    State
	Listings []string // profile links that match the name and a known city, best first
	Possible []string // profile links that match the name only
	Reason   string   // a short reason, safe to log: never contains page text
}

// Matcher holds what counts as a match: the name, and every place the person has lived.
type Matcher struct {
	First  string
	Last   string
	Places []string // city names and two-letter states, any case
}

var blockedMarkers = []string{
	"just a moment", "attention required", "access denied", "verify you are human",
	"verifying you are human", "are you a robot", "are you human", "checking your browser",
	"pardon our interruption", "request unsuccessful", "403 forbidden", "please enable cookies",
	"unusual traffic", "cf-challenge", "challenge-platform", "px-captcha", "captcha-delivery",
}

var notFoundMarkers = []string{
	"no results", "no records found", "no record found", "we could not find", "we couldn't find",
	"we could not locate", "0 results", "no matches", "did not match any", "no people found",
	"returned no results", "no one found", "nothing found", "found 0", "no exact matches",
}

// Classify reads a search page loaded for site.
func Classify(site Site, p Page, m Matcher) Result {
	if p.CaptchaBlocking {
		return Result{State: StateBlocked, Reason: "captcha"}
	}
	title := strings.ToLower(p.Title)
	for _, mk := range blockedMarkers {
		if strings.Contains(title, mk) {
			return Result{State: StateBlocked, Reason: "bot wall"}
		}
	}
	landed, err := url.Parse(p.LandedURL)
	if err != nil || !site.OwnsHost(landed.Hostname()) {
		return Result{State: StateUnknown, Reason: "left the site"}
	}

	text, anchors := extract(p.HTML, landed)
	head := text
	if len(head) > 3000 {
		head = head[:3000]
	}
	for _, mk := range blockedMarkers {
		if strings.Contains(head, mk) && len(text) < 6000 {
			return Result{State: StateBlocked, Reason: "bot wall"}
		}
	}

	first, last := norm(m.First), norm(m.Last)
	var places []string
	for _, pl := range m.Places {
		if pl = norm(pl); pl != "" {
			places = append(places, pl)
		}
	}
	// Profile links that carry the name, in page order.
	var hits []anchor
	var bounds []int // where each name-bearing link starts, on any site: a card ends there
	seen := make(map[string]bool)
	for _, a := range anchors {
		if hasWord(a.text, first) && hasWord(a.text, last) {
			bounds = append(bounds, a.offset)
		}
		if seen[a.href] || !site.OwnsHost(hostOf(a.href)) {
			continue
		}
		if site.ListingPath != "" && !strings.HasPrefix(pathOf(a.href), site.ListingPath) {
			continue
		}
		if !hasWord(a.text, first) || !hasWord(a.text, last) {
			continue
		}
		seen[a.href] = true
		hits = append(hits, a)
	}
	var listed, possible []string
	for _, a := range hits {
		// The result card: from this link to the next link that names the person, at most
		// 600 characters.
		end := a.offset + 600
		for _, b := range bounds {
			if b > a.offset && b < end {
				end = b
				break
			}
		}
		if end > len(text) {
			end = len(text)
		}
		card := text[a.offset:end]
		matched := false
		for _, pl := range places {
			if hasPhrase(card, pl) {
				matched = true
				break
			}
		}
		if matched {
			listed = append(listed, a.href)
		} else {
			possible = append(possible, a.href)
		}
	}
	switch {
	case len(listed) > 0:
		return Result{State: StateListed, Listings: cap5(listed), Possible: cap5(possible), Reason: "name and place"}
	case len(possible) > 0:
		return Result{State: StatePossible, Possible: cap5(possible), Reason: "name only"}
	}
	for _, mk := range notFoundMarkers {
		if strings.Contains(text, mk) {
			return Result{State: StateNotFound, Reason: "no match"}
		}
	}
	// A results page that names the person in plain text but links no profile we could pick
	// out still counts as a possible listing, so it is not quietly called clean.
	if hasWord(text, first) && hasWord(text, last) && containsAll(text, first+" ", last) {
		return Result{State: StatePossible, Reason: "name in page"}
	}
	return Result{State: StateUnknown, Reason: "unreadable"}
}

type anchor struct {
	href   string
	text   string
	offset int // where the anchor's text starts in the page text
}

// extract walks the HTML once, returning lower-case visible text and the links in it.
func extract(doc string, base *url.URL) (string, []anchor) {
	z := html.NewTokenizer(strings.NewReader(doc))
	var text strings.Builder
	var anchors []anchor
	skip := 0
	var cur *anchor
	var curText strings.Builder
	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			return strings.TrimSpace(text.String()), anchors
		case html.StartTagToken, html.SelfClosingTagToken:
			name, hasAttr := z.TagName()
			tag := string(name)
			if tag == "script" || tag == "style" || tag == "noscript" || tag == "template" {
				if tt == html.StartTagToken {
					skip++
				}
				continue
			}
			if tag == "a" && tt == html.StartTagToken {
				var href string
				for hasAttr {
					var k, v []byte
					k, v, hasAttr = z.TagAttr()
					if string(k) == "href" {
						href = string(v)
					}
				}
				if u, err := base.Parse(strings.TrimSpace(href)); err == nil && (u.Scheme == "https" || u.Scheme == "http") {
					u.Fragment = ""
					appendText(&text, " ")
					cur = &anchor{href: u.String(), offset: text.Len()}
					curText.Reset()
				}
			}
			appendText(&text, " ")
		case html.EndTagToken:
			name, _ := z.TagName()
			tag := string(name)
			if (tag == "script" || tag == "style" || tag == "noscript" || tag == "template") && skip > 0 {
				skip--
				continue
			}
			if tag == "a" && cur != nil {
				cur.text = collapse(curText.String())
				anchors = append(anchors, *cur)
				cur = nil
			}
			appendText(&text, " ")
		case html.TextToken:
			if skip > 0 {
				continue
			}
			t := strings.ToLower(string(z.Text()))
			appendText(&text, t)
			if cur != nil {
				curText.WriteString(t)
				curText.WriteByte(' ')
			}
		}
	}
}

// appendText adds s to b with every run of white space shown as one space.
func appendText(b *strings.Builder, s string) {
	for _, f := range strings.FieldsFunc(s, unicode.IsSpace) {
		if b.Len() > 0 {
			if last := b.String()[b.Len()-1]; last != ' ' {
				b.WriteByte(' ')
			}
		}
		b.WriteString(f)
	}
	if s != "" && unicode.IsSpace(rune(s[len(s)-1])) && b.Len() > 0 && b.String()[b.Len()-1] != ' ' {
		b.WriteByte(' ')
	}
}

func collapse(s string) string { return strings.Join(strings.Fields(s), " ") }

func norm(s string) string { return collapse(strings.ToLower(s)) }

// hasWord reports whether w appears in s as a whole word.
func hasWord(s, w string) bool { return hasPhrase(s, w) }

// hasPhrase reports whether phrase appears in s with no letter on either side.
func hasPhrase(s, phrase string) bool {
	if phrase == "" {
		return false
	}
	for i := 0; ; {
		j := strings.Index(s[i:], phrase)
		if j < 0 {
			return false
		}
		j += i
		beforeOK := j == 0 || !isWordRune(rune(s[j-1]))
		k := j + len(phrase)
		afterOK := k >= len(s) || !isWordRune(rune(s[k]))
		if beforeOK && afterOK {
			return true
		}
		i = j + 1
	}
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}

func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil {
		return u.Hostname()
	}
	return ""
}

func pathOf(raw string) string {
	if u, err := url.Parse(raw); err == nil {
		return u.Path
	}
	return ""
}

func cap5(s []string) []string {
	if len(s) > 5 {
		return s[:5]
	}
	return s
}
