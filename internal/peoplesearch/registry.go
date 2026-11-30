// Package peoplesearch handles people-search sites: the sites that publish a profile page
// for a person, which emailed requests do not remove. Each site is checked by loading its
// own search page, and removal goes through the site's own form or portal.
package peoplesearch

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/eraser-privacy/eraser/internal/broker"
)

// Method is how a site takes removals.
type Method string

const (
	// MethodForm is a web form on the site, sometimes behind a CAPTCHA.
	MethodForm Method = "form"
	// MethodFormEmailConfirm is a web form followed by a link the site emails.
	MethodFormEmailConfirm Method = "form_email_confirm"
	// MethodPortal2FA is an account portal that needs a code sent to the person.
	MethodPortal2FA Method = "portal_2fa"
	// MethodPhoneVerify is a form that needs a code read out by an automated phone call.
	MethodPhoneVerify Method = "phone_verify"
	// MethodDefunct marks a site that no longer publishes listings.
	MethodDefunct Method = "defunct"
)

// Who says who can finish a site's removal.
type Who string

const (
	// WhoAuto: Eraser can fill and send the form itself when no CAPTCHA blocks it.
	WhoAuto Who = "auto"
	// WhoAssist: Eraser finds the listing and fills what it can; a person finishes the CAPTCHA.
	WhoAssist Who = "assist"
	// WhoYou: only the person can do it (phone call, 2FA account, ID upload).
	WhoYou Who = "you"
)

// Field names a profile value a removal form may need. Anything not listed is never
// typed into that site's form.
type Field string

const (
	FieldEmail      Field = "email"
	FieldFirstName  Field = "first_name"
	FieldLastName   Field = "last_name"
	FieldFullName   Field = "full_name"
	FieldCity       Field = "city"
	FieldState      Field = "state"
	FieldListingURL Field = "listing_url"
)

// Site is one people-search site.
type Site struct {
	ID         string   `yaml:"id"`
	Name       string   `yaml:"name"`
	Domains    []string `yaml:"domains"`
	RemovalURL string   `yaml:"removal_url"`
	// SearchURL is a template for the site's own name search; see Render. Empty means the
	// site cannot be checked automatically.
	SearchURL string `yaml:"search_url,omitempty"`
	// ListingPath is the path prefix of a profile page, used to pick listing links out of a
	// results page. Empty means any same-site link whose text has the person's name.
	ListingPath string   `yaml:"listing_path,omitempty"`
	Method      Method   `yaml:"method"`
	Captcha     bool     `yaml:"captcha,omitempty"`
	Who         Who      `yaml:"who"`
	Sends       []Field  `yaml:"sends,omitempty"`
	Covers      []string `yaml:"covers,omitempty"`
	// EmailOK is true only for sites known to act on emailed requests. Sites without it are
	// left out of the monthly email run, which saves sending them the profile for nothing.
	EmailOK  bool   `yaml:"email_ok,omitempty"`
	Notes    string `yaml:"notes,omitempty"`
	Verified string `yaml:"verified,omitempty"`
}

// Registry is the list of people-search sites.
type Registry struct {
	Version int      `yaml:"version"`
	Updated string   `yaml:"updated"`
	Sources []string `yaml:"sources,omitempty"`
	Sites   []Site   `yaml:"sites"`
}

var validFields = map[Field]bool{
	FieldEmail: true, FieldFirstName: true, FieldLastName: true, FieldFullName: true,
	FieldCity: true, FieldState: true, FieldListingURL: true,
}

// Load reads and checks a registry file.
func Load(path string) (*Registry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read people-search registry: %w", err)
	}
	return Parse(data)
}

// Parse decodes and checks registry YAML.
func Parse(data []byte) (*Registry, error) {
	var r Registry
	if err := yaml.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("failed to parse people-search registry: %w", err)
	}
	if err := r.Validate(); err != nil {
		return nil, err
	}
	return &r, nil
}

// Validate rejects entries that would send data somewhere unexpected.
func (r *Registry) Validate() error {
	seen := make(map[string]bool)
	for i := range r.Sites {
		s := &r.Sites[i]
		if s.ID == "" || s.Name == "" {
			return fmt.Errorf("people-search site #%d: id and name are required", i+1)
		}
		if seen[s.ID] {
			return fmt.Errorf("people-search site %s: duplicate id", s.ID)
		}
		seen[s.ID] = true
		if len(s.Domains) == 0 {
			return fmt.Errorf("people-search site %s: at least one domain is required", s.ID)
		}
		for j, d := range s.Domains {
			d = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(d), "www."))
			if d == "" || strings.ContainsAny(d, "/:@ ") || broker.IsSharedHost(d) {
				return fmt.Errorf("people-search site %s: bad domain %q", s.ID, d)
			}
			s.Domains[j] = d
		}
		switch s.Method {
		case MethodForm, MethodFormEmailConfirm, MethodPortal2FA, MethodPhoneVerify, MethodDefunct:
		default:
			return fmt.Errorf("people-search site %s: unknown method %q", s.ID, s.Method)
		}
		switch s.Who {
		case WhoAuto, WhoAssist, WhoYou:
		default:
			return fmt.Errorf("people-search site %s: unknown who %q", s.ID, s.Who)
		}
		for _, f := range s.Sends {
			if !validFields[f] {
				return fmt.Errorf("people-search site %s: unknown field %q in sends", s.ID, f)
			}
		}
		for _, raw := range []string{s.RemovalURL, s.SearchURL} {
			if raw == "" {
				continue
			}
			if !s.OwnsURL(raw) {
				return fmt.Errorf("people-search site %s: %q is not on the site's own domains", s.ID, raw)
			}
		}
		if s.Method != MethodDefunct && s.RemovalURL == "" {
			return fmt.Errorf("people-search site %s: removal_url is required", s.ID)
		}
	}
	return nil
}

// OwnsURL reports whether raw is an https URL on one of the site's domains or a subdomain.
// Template placeholders are allowed in the path and query.
func (s Site) OwnsURL(raw string) bool {
	u, err := url.Parse(strings.NewReplacer("{", "", "}", "").Replace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	return s.OwnsHost(u.Hostname())
}

// OwnsHost reports whether host is one of the site's domains or a subdomain of one.
func (s Site) OwnsHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, d := range s.Domains {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

// Active reports whether the site still publishes listings.
func (s Site) Active() bool { return s.Method != MethodDefunct }

// Checkable reports whether the site can be searched automatically.
func (s Site) Checkable() bool { return s.Active() && s.SearchURL != "" }

// Sends reports whether a removal form on this site may be given field f.
func (s Site) SendsField(f Field) bool {
	for _, x := range s.Sends {
		if x == f {
			return true
		}
	}
	return false
}

// Find returns the site with the given id, or nil.
func (r *Registry) Find(id string) *Site {
	id = strings.ToLower(strings.TrimSpace(id))
	for i := range r.Sites {
		if r.Sites[i].ID == id {
			return &r.Sites[i]
		}
	}
	return nil
}

// ForHost returns the site that owns host, or nil.
func (r *Registry) ForHost(host string) *Site {
	for i := range r.Sites {
		if r.Sites[i].OwnsHost(host) {
			return &r.Sites[i]
		}
	}
	return nil
}

// ActiveSites returns the sites that still publish listings, sorted by id.
func (r *Registry) ActiveSites() []Site {
	var out []Site
	for _, s := range r.Sites {
		if s.Active() {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// HandlesBroker reports whether broker b is a people-search site that does not act on
// email, so the email run should leave it to this package.
func (r *Registry) HandlesBroker(b broker.Broker) (*Site, bool) {
	if s := r.Find(b.ID); s != nil {
		return s, !s.EmailOK
	}
	for _, raw := range []string{b.Website, b.OptOutURL} {
		if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
			if s := r.ForHost(u.Hostname()); s != nil {
				return s, !s.EmailOK
			}
		}
	}
	return nil, false
}

// AsBrokers returns the active sites as broker records, so the reply monitor and the
// confirmation step recognise mail and links from them. They carry no email address and
// must never be handed to the email run.
func (r *Registry) AsBrokers() []broker.Broker {
	var out []broker.Broker
	for _, s := range r.ActiveSites() {
		// One record per domain, so mail from any of a site's brands is recognised.
		for _, d := range s.Domains {
			out = append(out, broker.Broker{
				ID: s.ID, Name: s.Name, Website: "https://" + d,
				OptOutURL: s.RemovalURL, Region: "us", Category: "people-search",
			})
		}
	}
	return out
}

// DefaultPath finds data/people_search.yaml next to the broker list.
func DefaultPath(brokerPath string) string {
	return filepath.Join(filepath.Dir(brokerPath), "people_search.yaml")
}
