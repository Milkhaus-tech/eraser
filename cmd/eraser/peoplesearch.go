package main

import (
	"bufio"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/eraser-privacy/eraser/internal/broker"
	"github.com/eraser-privacy/eraser/internal/browser"
	"github.com/eraser-privacy/eraser/internal/config"
	"github.com/eraser-privacy/eraser/internal/history"
	"github.com/eraser-privacy/eraser/internal/peoplesearch"
)

var peopleSearchFile string

func resolvePeopleSearchPath() string {
	if peopleSearchFile != "" {
		return peopleSearchFile
	}
	return peoplesearch.DefaultPath(resolveBrokerPath())
}

func loadPeopleSearchRegistry() (*peoplesearch.Registry, error) {
	return peoplesearch.Load(resolvePeopleSearchPath())
}

// loadBrokersForReplies is the broker list plus the people-search sites, so replies and
// confirmation links from those sites are recognised. Never use it for the email run.
func loadBrokersForReplies() (*broker.BrokerDatabase, error) {
	db, err := broker.LoadFromFile(resolveBrokerPath())
	if err != nil {
		return nil, err
	}
	reg, err := loadPeopleSearchRegistry()
	if err != nil {
		return db, nil
	}
	have := make(map[string]bool, len(db.Brokers))
	for _, b := range db.Brokers {
		have[b.ID+"\x00"+b.Website] = true
	}
	for _, b := range reg.AsBrokers() {
		if !have[b.ID+"\x00"+b.Website] {
			db.Brokers = append(db.Brokers, b)
		}
	}
	return db, nil
}

func peopleSearchCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "people-search",
		Aliases: []string{"ps"},
		Short:   "Find and remove your listings on people-search sites",
		Long: `People-search sites publish a profile page about you, and emailed requests do not
take it down. This command checks each site's own search for your listing, opens the
site's removal form with only the fields that site needs, and keeps each site in the
monthly report until a later check finds no listing.

  eraser people-search plan       # what each site would be sent; sends nothing
  eraser people-search scan       # search each site for your listing
  eraser people-search remove --visible   # fill removal forms in a window you can see
  eraser people-search done spokeo        # you removed it by hand
  eraser people-search status`,
	}
	cmd.PersistentFlags().StringVar(&peopleSearchFile, "sites", "", "people-search site list (default data/people_search.yaml)")
	cmd.AddCommand(psPlanCmd(), psScanCmd(), psRemoveCmd(), psDoneCmd(), psStatusCmd())
	return cmd
}

// ---- plan -----------------------------------------------------------------------------

func psPlanCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "plan",
		Short: "List every site, who finishes it, and exactly which of your details it is sent",
		RunE: func(cmd *cobra.Command, args []string) error {
			reg, err := loadPeopleSearchRegistry()
			if err != nil {
				return err
			}
			cfg, _ := config.Load(resolveConfigPath())
			fmt.Printf("People-search sites (%d active, list updated %s)\n\n", len(reg.ActiveSites()), reg.Updated)
			for _, s := range reg.ActiveSites() {
				check := "checked automatically"
				if !s.Checkable() {
					check = "not checkable automatically"
				}
				fmt.Printf("%-26s %-7s %s\n", s.Name, s.Who, check)
				if s.SearchURL != "" {
					fmt.Printf("    search sends:  your name and each city/state in people_search.locations\n")
				}
				fmt.Printf("    removal sends: %s\n", describeFields(s))
				if len(s.Covers) > 0 {
					fmt.Printf("    also covers:   %s\n", strings.Join(s.Covers, ", "))
				}
			}
			fmt.Println()
			fmt.Println("Never sent to any people-search site: street address, phone, date of birth.")
			if cfg == nil || !cfg.PeopleSearch.Enabled {
				fmt.Println("people_search.enabled is off in your config, so scan and remove will not run yet.")
			}
			return nil
		},
	}
}

func describeFields(s peoplesearch.Site) string {
	if s.Who == peoplesearch.WhoYou {
		return "nothing from Eraser (you do this one)"
	}
	if len(s.Sends) == 0 {
		return "nothing"
	}
	names := map[peoplesearch.Field]string{
		peoplesearch.FieldEmail: "email", peoplesearch.FieldFirstName: "first name",
		peoplesearch.FieldLastName: "last name", peoplesearch.FieldFullName: "full name",
		peoplesearch.FieldCity: "city", peoplesearch.FieldState: "state",
		peoplesearch.FieldListingURL: "link to your listing",
	}
	var out []string
	for _, f := range s.Sends {
		out = append(out, names[f])
	}
	return strings.Join(out, ", ")
}

// ---- scan -----------------------------------------------------------------------------

func psScanCmd() *cobra.Command {
	var siteID string
	var visible bool
	cmd := &cobra.Command{
		Use:   "scan",
		Short: "Search each people-search site for your listing and record what it shows",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runPeopleSearchScan(siteID, !visible)
		},
	}
	cmd.Flags().StringVar(&siteID, "site", "", "only this site id")
	cmd.Flags().BoolVar(&visible, "visible", false, "show the browser window")
	return cmd
}

type psSetup struct {
	cfg     *config.Config
	reg     *peoplesearch.Registry
	store   *history.Store
	people  []peoplesearch.Person
	matcher peoplesearch.Matcher
}

func openPeopleSearch() (*psSetup, error) {
	cfg, err := config.Load(resolveConfigPath())
	if err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}
	if !cfg.PeopleSearch.Enabled {
		return nil, fmt.Errorf("people_search.enabled is off in %s; run 'eraser people-search plan' to see what turning it on sends, then set it to true", resolveConfigPath())
	}
	if cfg.Profile.FirstName == "" || cfg.Profile.LastName == "" {
		return nil, fmt.Errorf("profile: first_name and last_name are required")
	}
	reg, err := loadPeopleSearchRegistry()
	if err != nil {
		return nil, err
	}
	locations := cfg.PeopleSearch.Locations
	if len(locations) == 0 && cfg.Profile.City != "" && cfg.Profile.State != "" {
		locations = []string{cfg.Profile.City + ", " + cfg.Profile.State}
	}
	if len(locations) == 0 {
		return nil, fmt.Errorf("people_search.locations is empty; add every \"City, ST\" you have lived in recently")
	}
	m := peoplesearch.Matcher{First: cfg.Profile.FirstName, Last: cfg.Profile.LastName}
	var people []peoplesearch.Person
	for _, loc := range locations {
		city, state, err := peoplesearch.ParseLocation(loc)
		if err != nil {
			return nil, err
		}
		people = append(people, peoplesearch.Person{FirstName: cfg.Profile.FirstName, LastName: cfg.Profile.LastName, City: city, State: state})
		m.Places = append(m.Places, city)
	}
	store, err := history.NewStore(history.DefaultDBPath())
	if err != nil {
		return nil, fmt.Errorf("failed to initialize history: %w", err)
	}
	return &psSetup{cfg: cfg, reg: reg, store: store, people: people, matcher: m}, nil
}

// rank orders check results by how much they need attention; the worst result across a
// person's locations is what counts for a site.
var rank = map[peoplesearch.State]int{
	peoplesearch.StateNotFound: 0, peoplesearch.StateUnknown: 1, peoplesearch.StateBlocked: 2,
	peoplesearch.StatePossible: 3, peoplesearch.StateListed: 4,
}

func runPeopleSearchScan(siteID string, headless bool) error {
	ps, err := openPeopleSearch()
	if err != nil {
		return err
	}
	defer ps.store.Close()

	statuses, err := ps.store.GetSiteStatuses()
	if err != nil {
		return err
	}
	bcfg := browser.DefaultConfig()
	bcfg.Headless = headless
	bcfg.Timeout = 75 * time.Second
	b, err := browser.New(bcfg, &config.Profile{})
	if err != nil {
		return fmt.Errorf("failed to start browser: %w", err)
	}
	defer b.Close()

	counts := map[peoplesearch.State]int{}
	checked := 0
	for _, site := range ps.reg.ActiveSites() {
		if siteID != "" && site.ID != siteID {
			continue
		}
		prev := statuses[site.ID]
		if !site.Checkable() {
			if prev.SiteID == "" {
				st := history.SiteStatus{SiteID: site.ID, SiteName: site.Name, State: string(peoplesearch.StateUnchecked)}
				if site.Who == peoplesearch.WhoYou {
					st.State = string(peoplesearch.StateManual)
				}
				if err := ps.store.PutSiteStatus(st, "added", ""); err != nil {
					return err
				}
			}
			continue
		}
		if checked > 0 {
			time.Sleep(time.Duration(ps.cfg.PeopleSearch.DelaySec) * time.Second)
		}
		checked++

		best := peoplesearch.Result{State: peoplesearch.StateNotFound}
		for _, person := range ps.people {
			u, err := peoplesearch.Render(site.SearchURL, person)
			if err != nil {
				return fmt.Errorf("%s: %w", site.ID, err)
			}
			snap, err := b.Snapshot(u)
			var r peoplesearch.Result
			if err != nil {
				r = peoplesearch.Result{State: peoplesearch.StateUnknown, Reason: "did not load"}
			} else {
				r = peoplesearch.Classify(site, peoplesearch.Page{
					LandedURL: snap.LandedURL, Title: snap.Title, HTML: snap.HTML, CaptchaBlocking: snap.CaptchaBlocking,
				}, ps.matcher)
			}
			// Keep which searched place matched, so the report can say whether a listing
			// sits under an old address or the current one.
			if r.State == peoplesearch.StateListed || r.State == peoplesearch.StatePossible {
				r.Reason += " (" + person.City + ", " + person.State + ")"
			}
			if rank[r.State] > rank[best.State] {
				best = r
			} else if r.State == best.State {
				best.Listings = append(best.Listings, r.Listings...)
				best.Possible = append(best.Possible, r.Possible...)
				if r.Reason != "" && !strings.Contains(best.Reason, r.Reason) {
					best.Reason += "; " + r.Reason
				}
			}
		}
		next, event := advance(prev, site, best, time.Now().UTC())
		if err := ps.store.PutSiteStatus(next, event, best.Reason); err != nil {
			return err
		}
		counts[peoplesearch.State(next.State)]++
		fmt.Printf("%-26s %-10s %s\n", site.Name, next.State, best.Reason)
	}
	fmt.Println()
	fmt.Printf("Checked %d sites: %d listed, %d possible, %d removal pending, %d removed, %d clear, %d blocked or unreadable\n",
		checked, counts[peoplesearch.StateListed], counts[peoplesearch.StatePossible], counts[peoplesearch.StateRequested],
		counts[peoplesearch.StateRemoved], counts[peoplesearch.StateNotFound],
		counts[peoplesearch.StateBlocked]+counts[peoplesearch.StateUnknown])
	return nil
}

// requestGrace is how long a site gets to act on a removal before a listing that is still
// there counts as listed again.
const requestGrace = 21 * 24 * time.Hour

// advance works out a site's new status from its old one and a fresh check.
func advance(prev history.SiteStatus, site peoplesearch.Site, r peoplesearch.Result, now time.Time) (history.SiteStatus, string) {
	next := prev
	next.SiteID, next.SiteName = site.ID, site.Name
	next.CheckedAt = now
	next.Reason = r.Reason
	prevState := peoplesearch.State(prev.State)
	wasListed := prevState == peoplesearch.StateListed || prevState == peoplesearch.StatePossible ||
		prevState == peoplesearch.StateRequested || !prev.ListedAt.IsZero() && prevState != peoplesearch.StateRemoved

	switch r.State {
	case peoplesearch.StateListed, peoplesearch.StatePossible:
		link := ""
		if len(r.Listings) > 0 {
			link = r.Listings[0]
		} else if len(r.Possible) > 0 {
			link = r.Possible[0]
		}
		if link != "" {
			next.ListingURL = link
		}
		if prevState == peoplesearch.StateRequested && now.Sub(prev.RequestedAt) < requestGrace {
			return next, "still listed, within grace"
		}
		next.State = string(r.State)
		if next.ListedAt.IsZero() || prevState == peoplesearch.StateRemoved || prevState == peoplesearch.StateNotFound {
			next.ListedAt = now
		}
		next.RemovedAt = time.Time{}
		switch prevState {
		case peoplesearch.StateRemoved:
			return next, "relisted"
		case peoplesearch.StateRequested:
			return next, "still listed after request"
		}
		return next, "listed"
	case peoplesearch.StateNotFound:
		if wasListed {
			next.State = string(peoplesearch.StateRemoved)
			next.RemovedAt = now
			return next, "removed"
		}
		if prevState == peoplesearch.StateRemoved {
			return next, "still removed"
		}
		next.State = string(peoplesearch.StateNotFound)
		return next, "clear"
	default: // blocked or unknown: keep what we knew, but say the check failed
		if prevState == peoplesearch.StateRequested || prevState == peoplesearch.StateListed ||
			prevState == peoplesearch.StatePossible || prevState == peoplesearch.StateRemoved {
			return next, "check failed"
		}
		next.State = string(r.State)
		return next, "check failed"
	}
}

// ---- remove ---------------------------------------------------------------------------

func psRemoveCmd() *cobra.Command {
	var siteID string
	var visible, submit bool
	cmd := &cobra.Command{
		Use:   "remove",
		Short: "Open each listed site's removal form and fill only what that site needs",
		Long: `For every site where a scan found your listing, open the site's removal page and fill
in only the fields that site is allowed (see 'plan').

Headless (the default), a form is only sent when the site has no CAPTCHA and both
people_search.submit and --submit are on. With --visible, a browser window opens on your
own screen: Eraser fills the form, you clear the CAPTCHA, check the form and press the
site's own send button, then type d here. Sites marked "you" are listed for you to do by
hand. Either way, the next scan checks whether the listing is really gone.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runPeopleSearchRemove(siteID, visible, submit)
		},
	}
	cmd.Flags().StringVar(&siteID, "site", "", "only this site id")
	cmd.Flags().BoolVar(&visible, "visible", false, "open a window and wait for you at each CAPTCHA")
	cmd.Flags().BoolVar(&submit, "submit", false, "send forms (also needs people_search.submit in config)")
	return cmd
}

// fieldsFor is the profile cut down to what site may be sent.
// fieldsFor cuts the profile down to the fields the site's form takes. contact, when set,
// is typed in place of the profile's email.
func fieldsFor(site peoplesearch.Site, p config.Profile, contact string) *config.Profile {
	out := &config.Profile{}
	for _, f := range site.Sends {
		switch f {
		case peoplesearch.FieldEmail:
			out.Email = p.Email
			if contact != "" {
				out.Email = contact
			}
		case peoplesearch.FieldFirstName:
			out.FirstName = p.FirstName
		case peoplesearch.FieldLastName:
			out.LastName = p.LastName
		case peoplesearch.FieldFullName:
			out.FirstName, out.LastName = p.FirstName, p.LastName
		case peoplesearch.FieldCity:
			out.City = p.City
		case peoplesearch.FieldState:
			out.State = p.State
		}
	}
	return out
}

func runPeopleSearchRemove(siteID string, visible, submit bool) error {
	ps, err := openPeopleSearch()
	if err != nil {
		return err
	}
	defer ps.store.Close()
	statuses, err := ps.store.GetSiteStatuses()
	if err != nil {
		return err
	}
	send := submit && ps.cfg.PeopleSearch.Submit

	var todo []peoplesearch.Site
	var yours []peoplesearch.Site
	for _, site := range ps.reg.ActiveSites() {
		if siteID != "" && site.ID != siteID {
			continue
		}
		st := statuses[site.ID]
		// Without --site, only sites where a scan found the name and a known city. Naming
		// a site works on any state, for a "possible" match you have checked yourself.
		if siteID == "" && st.State != string(peoplesearch.StateListed) {
			continue
		}
		if site.Who == peoplesearch.WhoYou {
			yours = append(yours, site)
			continue
		}
		todo = append(todo, site)
	}
	if len(todo) == 0 && len(yours) == 0 {
		fmt.Println("Nothing to remove: no site shows a confirmed listing. Run 'eraser people-search scan' first.")
		return nil
	}

	bcfg := browser.DefaultConfig()
	bcfg.Headless = !visible
	bcfg.Timeout = 10 * time.Minute
	in := bufio.NewReader(os.Stdin)
	if visible {
		bcfg.WaitForUser = true
		bcfg.WaitCallback = func() error {
			fmt.Print("   Clear the CAPTCHA in the window, then press Enter here (s to skip this site): ")
			line, err := in.ReadString('\n')
			if err != nil {
				return err
			}
			if strings.TrimSpace(strings.ToLower(line)) == "s" {
				return fmt.Errorf("skipped")
			}
			return nil
		}
	} else {
		bcfg.Timeout = 90 * time.Second
	}
	b, err := browser.New(bcfg, &config.Profile{})
	if err != nil {
		return fmt.Errorf("failed to start browser: %w", err)
	}
	defer b.Close()

	for _, site := range todo {
		st := statuses[site.ID]
		if site.SendsField(peoplesearch.FieldListingURL) && st.ListingURL == "" {
			fmt.Printf("%-26s skipped: no listing link recorded; open %s\n", site.Name, site.RemovalURL)
			continue
		}
		if !visible && (site.Captcha || site.Who != peoplesearch.WhoAuto) {
			fmt.Printf("%-26s needs you (CAPTCHA): run with --visible, or open %s\n", site.Name, site.RemovalURL)
			continue
		}
		fmt.Printf("%-26s opening removal page\n", site.Name)
		allow := func(landed string) bool { return site.OwnsURL(landed) }
		res, err := b.FillRemovalForm(site.RemovalURL, site.ID, fieldsFor(site, ps.cfg.Profile, ps.cfg.PeopleSearch.ContactEmail), st.ListingURL, send, allow)
		switch {
		case err != nil:
			fmt.Printf("    not sent: %s\n", safeReason(res, err))
			continue
		case res.SubmitAttempted && res.Success:
			st.SiteID, st.SiteName = site.ID, site.Name
			st.State = string(peoplesearch.StateRequested)
			st.RequestedAt = time.Now().UTC()
			if err := ps.store.PutSiteStatus(st, "requested", "form sent by eraser"); err != nil {
				return err
			}
			fmt.Println("    sent; the next scan checks that the listing is gone")
			if site.Method == peoplesearch.MethodFormEmailConfirm {
				fmt.Println("    the site emails a link to finish; 'eraser confirm --pending' clicks it")
			}
		default:
			fmt.Printf("    filled %s but not sent: %s\n", strings.Join(res.FieldsFilled, ", "), safeReason(res, nil))
			if visible {
				fmt.Println("    Check the form, finish any steps the site asks for, and press its own send button.")
				fmt.Print("    Then type d and Enter to mark it done, or just Enter to leave it open: ")
				line, _ := in.ReadString('\n')
				if strings.TrimSpace(strings.ToLower(line)) == "d" {
					if err := markDone(ps.store, site, st); err != nil {
						return err
					}
				}
			}
		}
	}
	if len(yours) > 0 {
		fmt.Println()
		fmt.Println("These only you can do:")
		for _, s := range yours {
			fmt.Printf("  %s: %s\n    %s\n", s.Name, s.RemovalURL, s.Notes)
		}
		fmt.Println("When you have, run: eraser people-search done <site>")
	}
	return nil
}

// safeReason is a short reason with no page text in it, fit for CI logs.
func safeReason(res *browser.FormResult, err error) string {
	switch {
	case err != nil && strings.Contains(err.Error(), "skipped"):
		return "skipped"
	case res != nil && res.CaptchaFound:
		return "CAPTCHA (" + res.CaptchaType + ")"
	case res != nil && strings.Contains(res.ErrorMessage, "untrusted host"):
		return "page redirected off the site; nothing was filled"
	case res != nil && len(res.FieldsFilled) == 0:
		return "no form fields recognised"
	case err != nil:
		return errorKind(err)
	}
	return "not submitted"
}

// errorKind names the kind of an error without its text, which can hold page content.
func errorKind(err error) string {
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "deadline") || strings.Contains(msg, "timeout"):
		return "timed out"
	case strings.Contains(msg, "net::err"):
		return "network error"
	case strings.Contains(msg, "unmarshal"):
		return "browser protocol error"
	case strings.Contains(msg, "navigation") || strings.Contains(msg, "load failed"):
		return "page did not load"
	case strings.Contains(msg, "certificate") || strings.Contains(msg, "tls"):
		return "TLS error"
	case strings.Contains(msg, "no such host") || strings.Contains(msg, "dns"):
		return "DNS error"
	case strings.Contains(msg, "connection refused") || strings.Contains(msg, "connection reset"):
		return "connection refused"
	case strings.Contains(msg, "403") || strings.Contains(msg, "forbidden"):
		return "refused by the site (403)"
	case strings.Contains(msg, "untrusted"):
		return "untrusted host"
	case strings.Contains(msg, "executable file not found") || strings.Contains(msg, "chrome"):
		return "browser did not start"
	}
	return "error"
}

// ---- done / status --------------------------------------------------------------------

func psDoneCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "done <site>",
		Short: "Record that you removed your listing on a site by hand",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			reg, err := loadPeopleSearchRegistry()
			if err != nil {
				return err
			}
			site := reg.Find(args[0])
			if site == nil {
				var ids []string
				for _, s := range reg.ActiveSites() {
					ids = append(ids, s.ID)
				}
				return fmt.Errorf("unknown site %q; known: %s", args[0], strings.Join(ids, ", "))
			}
			store, err := history.NewStore(history.DefaultDBPath())
			if err != nil {
				return err
			}
			defer store.Close()
			st, err := store.GetSiteStatus(site.ID)
			if err != nil {
				return err
			}
			var cur history.SiteStatus
			if st != nil {
				cur = *st
			}
			return markDone(store, *site, cur)
		},
	}
}

func markDone(store *history.Store, site peoplesearch.Site, st history.SiteStatus) error {
	st.SiteID, st.SiteName = site.ID, site.Name
	st.State = string(peoplesearch.StateRequested)
	st.RequestedAt = time.Now().UTC()
	if err := store.PutSiteStatus(st, "requested", "done by hand"); err != nil {
		return err
	}
	if site.Checkable() {
		fmt.Printf("%s: marked as requested. The next scan checks the listing is gone.\n", site.Name)
	} else {
		fmt.Printf("%s: marked as done. This site can't be checked automatically; recheck it by hand in six months.\n", site.Name)
	}
	return nil
}

func psStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show where each people-search site stands",
		RunE: func(cmd *cobra.Command, args []string) error {
			reg, err := loadPeopleSearchRegistry()
			if err != nil {
				return err
			}
			store, err := history.NewStore(history.DefaultDBPath())
			if err != nil {
				return err
			}
			defer store.Close()
			statuses, err := store.GetSiteStatuses()
			if err != nil {
				return err
			}
			sites := reg.ActiveSites()
			sort.Slice(sites, func(i, j int) bool { return sites[i].Name < sites[j].Name })
			for _, s := range sites {
				st := statuses[s.ID]
				state := st.State
				if state == "" {
					state = string(peoplesearch.StateUnchecked)
				}
				when := ""
				if !st.CheckedAt.IsZero() {
					when = "checked " + st.CheckedAt.Format("2006-01-02")
				}
				fmt.Printf("%-26s %-10s %-6s %s\n", s.Name, state, s.Who, when)
			}
			return nil
		},
	}
}

// peopleSearchOnly narrows the reply monitor to people-search sites, so a second machine
// running the people-search step does not process (and report) broker mail twice.
var peopleSearchOnly bool

func brokersForMonitor() (*broker.BrokerDatabase, error) {
	if !peopleSearchOnly {
		return loadBrokersForReplies()
	}
	reg, err := loadPeopleSearchRegistry()
	if err != nil {
		return nil, err
	}
	return &broker.BrokerDatabase{Brokers: reg.AsBrokers()}, nil
}
