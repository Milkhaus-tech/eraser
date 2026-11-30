package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/eraser-privacy/eraser/internal/config"
	"github.com/eraser-privacy/eraser/internal/digest"
	"github.com/eraser-privacy/eraser/internal/email"
	"github.com/eraser-privacy/eraser/internal/history"
	"github.com/eraser-privacy/eraser/internal/inbox"
	"github.com/eraser-privacy/eraser/internal/peoplesearch"
)

// openItemDays is how long a failed broker step stays in the report without a later
// success. Links in broker mail usually expire well before this, so past it the item is
// noise; the report says when an item will leave.
const openItemDays = 92

func runDigest(preview bool) error {
	cfg, err := config.Load(resolveConfigPath())
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}
	store, err := history.NewStore(history.DefaultDBPath())
	if err != nil {
		return fmt.Errorf("failed to initialize history: %w", err)
	}
	defer store.Close()

	report, keys, err := buildReport(store)
	if err != nil {
		return err
	}
	since, err := time.Parse(time.RFC3339, os.Getenv("ERASER_RUN_STARTED"))
	if err != nil {
		since = time.Now().Add(-24 * time.Hour)
	}
	if report.Confirmed, report.Submitted, err = store.GetAutomationTally(since); err != nil {
		return fmt.Errorf("failed to tally automated actions: %w", err)
	}
	fresh, err := store.PeekFresh(keys)
	if err != nil {
		return err
	}
	for i := range report.Items {
		report.Items[i].New = fresh["broker:"+report.Items[i].BrokerName+"\x00"+report.Items[i].URL]
	}
	for i := range report.Sites {
		report.Sites[i].New = fresh["site:"+report.Sites[i].Name+"\x00"+report.Sites[i].State]
	}

	subject, body := digest.RenderReport(report)
	needs := len(report.Items)
	for _, s := range report.Sites {
		if digest.NeedsYou(s) {
			needs++
		}
	}
	fmt.Printf("Monthly digest items: %d\n", needs)
	if preview {
		fmt.Println(subject)
		return nil
	}
	if needs == 0 && !anyNewlyRemoved(store) {
		return nil
	}
	sender, err := email.NewSender(cfg.Email)
	if err != nil {
		return fmt.Errorf("failed to initialize email sender: %w", err)
	}
	result := sender.Send(context.Background(), email.Message{
		To: cfg.Profile.Email, From: cfg.Email.From, ReplyTo: cfg.Email.ReplyTo,
		Subject: subject, Body: body,
	})
	if !result.Success {
		return fmt.Errorf("failed to send monthly digest: %w", result.Error)
	}
	if _, err := store.NoteReported(keys, time.Now()); err != nil {
		return fmt.Errorf("digest sent but failed to note what it showed: %w", err)
	}
	fmt.Println("Monthly digest sent")
	return nil
}

// buildReport gathers everything still open. Nothing leaves the report because it was
// shown once: broker steps leave when finished, when the broker later reports success, or
// after openItemDays; people-search sites leave when a check finds the listing gone.
func buildReport(store *history.Store) (digest.Report, []string, error) {
	var r digest.Report
	var keys []string
	seen := make(map[string]bool)
	add := func(name, kind, rawURL string, since time.Time) {
		key := "broker:" + name + "\x00" + rawURL
		if rawURL == "" || seen[key] {
			return
		}
		seen[key] = true
		keys = append(keys, key)
		r.Items = append(r.Items, digest.Item{BrokerName: name, Kind: kind, URL: rawURL, Since: since})
	}

	tasks, err := store.GetPendingTasks("", "pending")
	if err != nil {
		return r, nil, fmt.Errorf("failed to get pending tasks: %w", err)
	}
	for _, task := range tasks {
		add(task.BrokerName, "manual step", task.FormURL, task.CreatedAt)
	}
	open, err := store.GetOpenFailedActions(1000)
	if err != nil {
		return r, nil, fmt.Errorf("failed to get open items: %w", err)
	}
	cutoff := time.Now().AddDate(0, 0, -openItemDays)
	for _, resp := range open {
		if !resp.CreatedAt.IsZero() && resp.CreatedAt.Before(cutoff) {
			continue
		}
		suffix := "failed"
		if resp.ActionStatus == "skipped" {
			suffix = "not on a known broker domain, check it by hand"
		}
		switch resp.ResponseType {
		case "confirmation_required":
			add(resp.BrokerName, "link "+suffix, resp.ConfirmURL, resp.CreatedAt)
		case "form_required":
			add(resp.BrokerName, "form "+suffix, resp.FormURL, resp.CreatedAt)
		}
	}

	bounced, err := store.BouncedAddresses()
	if err != nil {
		return r, nil, err
	}
	r.Bounced = len(bounced)

	// People-search sites appear only where this machine has checked them.
	statuses, err := store.GetSiteStatuses()
	if err != nil {
		return r, nil, err
	}
	if len(statuses) == 0 {
		return r, keys, nil
	}
	reg, err := loadPeopleSearchRegistry()
	if err != nil {
		return r, keys, nil
	}
	for _, site := range reg.ActiveSites() {
		st, ok := statuses[site.ID]
		if !ok {
			continue
		}
		state := st.State
		// A site with no automatic check that the person marked done drops off after a
		// month; there is nothing more Eraser can tell them about it.
		if !site.Checkable() && state == string(peoplesearch.StateRequested) && time.Since(st.RequestedAt) > 31*24*time.Hour {
			continue
		}
		// A site only the person can do stays open until they mark it done, and one they
		// marked done stays "waiting" until a check (or, for unchecked sites, nothing) says
		// otherwise.
		if site.Who == peoplesearch.WhoYou && (state == string(peoplesearch.StateUnchecked) || state == string(peoplesearch.StateManual)) {
			state = string(peoplesearch.StateManual)
		}
		s := digest.Site{
			Name: site.Name, State: state, Who: string(site.Who),
			RemovalURL: site.RemovalURL, ListingURL: st.ListingURL,
		}
		switch state {
		case string(peoplesearch.StateListed), string(peoplesearch.StatePossible):
			s.Since = st.ListedAt
			if st.Reason == "still listed after request" {
				s.Note = "Still there after a request; try again."
			}
		case string(peoplesearch.StateRequested):
			s.Since = st.RequestedAt
		case string(peoplesearch.StateManual):
			s.Note = site.Notes
		}
		if site.Who == peoplesearch.WhoYou && s.Note == "" {
			s.Note = site.Notes
		}
		r.Sites = append(r.Sites, s)
		if digest.NeedsYou(s) {
			keys = append(keys, "site:"+s.Name+"\x00"+s.State)
		}
	}
	return r, keys, nil
}

func anyNewlyRemoved(store *history.Store) bool {
	statuses, err := store.GetSiteStatuses()
	if err != nil {
		return false
	}
	for _, st := range statuses {
		if st.State == string(peoplesearch.StateRemoved) && time.Since(st.RemovedAt) < 40*24*time.Hour {
			return true
		}
	}
	return false
}

// resolveCmd closes a broker item that was finished by hand.
func resolveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "resolve <id>...",
		Short: "Mark failed broker steps as finished by hand, so they leave the report",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := history.NewStore(history.DefaultDBPath())
			if err != nil {
				return err
			}
			defer store.Close()
			for _, a := range args {
				id, err := strconv.ParseInt(a, 10, 64)
				if err != nil {
					return fmt.Errorf("%q is not an item id", a)
				}
				if err := store.ResolveBrokerResponse(id); err != nil {
					return err
				}
				fmt.Printf("Resolved %d\n", id)
			}
			return nil
		},
	}
}

// recordBounces reads delivery failures from the inbox itself (bounces do not land in the
// broker folder) and marks each refused broker address so the next run skips it.
func recordBounces(cfg *config.Config, days int) error {
	db, err := loadBrokersForReplies()
	if err != nil {
		return err
	}
	inboxCfg := cfg.Inbox
	inboxCfg.Folder = "INBOX"
	m := inbox.NewMonitor(inboxCfg, db.Brokers)
	ctx := context.Background()
	if err := m.Connect(ctx); err != nil {
		return fmt.Errorf("could not connect to the inbox: %s", errorKind(err))
	}
	defer m.Disconnect()
	bounces, err := m.FetchBounceEmails(ctx, days)
	if err != nil {
		return fmt.Errorf("could not read bounces: %s", errorKind(err))
	}
	store, err := history.NewStore(history.DefaultDBPath())
	if err != nil {
		return err
	}
	defer store.Close()
	recorded := 0
	for i := range bounces {
		addr := strings.ToLower(inbox.ExtractBouncedRecipient(&bounces[i]))
		if addr == "" {
			continue
		}
		b := db.FindByEmail(addr)
		if b == nil {
			continue // not a broker address; leave it alone
		}
		if err := store.RecordBounce(addr, b.ID, bounces[i].ReceivedAt); err != nil {
			return err
		}
		recorded++
	}
	fmt.Printf("📭 Bounces: %d broker addresses refused mail and will be skipped\n", recorded)
	return nil
}

func bouncesCmd() *cobra.Command {
	var days int
	cmd := &cobra.Command{
		Use:   "bounces",
		Short: "Record broker addresses that refused mail, so the email run skips them",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(resolveConfigPath())
			if err != nil {
				return fmt.Errorf("failed to load config: %w", err)
			}
			if err := cfg.ValidateInbox(); err != nil {
				return err
			}
			return recordBounces(cfg, days)
		},
	}
	cmd.Flags().IntVar(&days, "days", 40, "how far back to look")
	return cmd
}
