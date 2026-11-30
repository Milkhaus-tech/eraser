package peoplesearch

import (
	"fmt"
	"net/url"
	"strings"
)

// Person is what a search needs: a name and one place they have lived.
type Person struct {
	FirstName string
	LastName  string
	City      string
	State     string // two-letter code, e.g. OR
}

// ParseLocation reads "City, ST" into a city and a state code.
func ParseLocation(s string) (city, state string, err error) {
	parts := strings.Split(s, ",")
	if len(parts) != 2 {
		return "", "", fmt.Errorf("location %q should look like \"City, ST\"", s)
	}
	city = strings.TrimSpace(parts[0])
	state = strings.ToUpper(strings.TrimSpace(parts[1]))
	if city == "" || StateName(state) == "" {
		return "", "", fmt.Errorf("location %q should look like \"City, ST\"", s)
	}
	return city, state, nil
}

// Render fills a search URL template. Placeholders:
//
//	{first} {last}            name as given, path-escaped
//	{first_l} {last_l}        lower case
//	{city} {state}            "Portland", "OR", query-escaped
//	{city_dash} {city_dash_l} "San-Jose", "san-jose"
//	{state_l}                 "or"
//	{state_name} {state_name_dash_l}  "New-York", "new-york"
func Render(tmpl string, p Person) (string, error) {
	if p.FirstName == "" || p.LastName == "" {
		return "", fmt.Errorf("a first and last name are needed to search")
	}
	needsPlace := strings.Contains(tmpl, "{city") || strings.Contains(tmpl, "{state")
	if needsPlace && (p.City == "" || StateName(p.State) == "") {
		return "", fmt.Errorf("this search needs a city and a two-letter state")
	}
	dash := func(s string) string { return strings.Join(strings.Fields(s), "-") }
	first, last := clean(p.FirstName), clean(p.LastName)
	stateName := StateName(p.State)
	r := strings.NewReplacer(
		"{first}", url.PathEscape(first),
		"{last}", url.PathEscape(last),
		"{first_l}", url.PathEscape(strings.ToLower(first)),
		"{last_l}", url.PathEscape(strings.ToLower(last)),
		"{city}", url.QueryEscape(p.City),
		"{city_dash}", url.PathEscape(dash(p.City)),
		"{city_dash_l}", url.PathEscape(strings.ToLower(dash(p.City))),
		"{state}", url.QueryEscape(strings.ToUpper(p.State)),
		"{state_l}", url.PathEscape(strings.ToLower(p.State)),
		"{state_name}", url.PathEscape(dash(stateName)),
		"{state_name_dash_l}", url.PathEscape(strings.ToLower(dash(stateName))),
	)
	out := r.Replace(tmpl)
	if strings.ContainsAny(out, "{}") {
		return "", fmt.Errorf("unknown placeholder in search template %q", tmpl)
	}
	return out, nil
}

// clean keeps letters, apostrophes and hyphens, so a name can't add path segments.
func clean(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		switch {
		case r == '\'' || r == '-':
			b.WriteRune(r)
		case r == ' ':
			b.WriteRune('-')
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r > 127:
			b.WriteRune(r)
		}
	}
	return b.String()
}

var stateNames = map[string]string{
	"AL": "Alabama", "AK": "Alaska", "AZ": "Arizona", "AR": "Arkansas", "CA": "California",
	"CO": "Colorado", "CT": "Connecticut", "DE": "Delaware", "DC": "District of Columbia",
	"FL": "Florida", "GA": "Georgia", "HI": "Hawaii", "ID": "Idaho", "IL": "Illinois",
	"IN": "Indiana", "IA": "Iowa", "KS": "Kansas", "KY": "Kentucky", "LA": "Louisiana",
	"ME": "Maine", "MD": "Maryland", "MA": "Massachusetts", "MI": "Michigan", "MN": "Minnesota",
	"MS": "Mississippi", "MO": "Missouri", "MT": "Montana", "NE": "Nebraska", "OR": "Oregon",
	"NH": "New Hampshire", "NJ": "New Jersey", "NM": "New Mexico", "NY": "New York",
	"NC": "North Carolina", "ND": "North Dakota", "OH": "Ohio", "OK": "Oklahoma", "NV": "Nevada",
	"PA": "Pennsylvania", "RI": "Rhode Island", "SC": "South Carolina", "SD": "South Dakota",
	"TN": "Tennessee", "TX": "Texas", "UT": "Utah", "VT": "Vermont", "VA": "Virginia",
	"WA": "Washington", "WV": "West Virginia", "WI": "Wisconsin", "WY": "Wyoming",
}

// StateName returns the full name for a two-letter US state code, or "".
func StateName(code string) string { return stateNames[strings.ToUpper(strings.TrimSpace(code))] }
