package browser

import (
	"context"
	"fmt"
	"strings"
	"time"

	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"

	"github.com/eraser-privacy/eraser/internal/config"
)

// matchUserAgent replaces a fixed, ageing user agent with one that matches the Chrome
// actually running, without the "Headless" marker. A user agent years older than the
// browser behind it is a common reason sites refuse to load.
func (b *Browser) matchUserAgent(ctx context.Context) {
	if b.uaSet {
		return
	}
	var product string
	err := chromedp.Run(ctx, chromedp.ActionFunc(func(ctx context.Context) error {
		var err error
		_, product, _, _, _, err = cdpbrowser.GetVersion().Do(ctx)
		return err
	}))
	if err != nil || product == "" {
		return
	}
	version := product[strings.LastIndex(product, "/")+1:]
	major := version
	if i := strings.Index(version, "."); i > 0 {
		major = version[:i]
	}
	ua := fmt.Sprintf("Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/%s.0.0.0 Safari/537.36", major)
	if chromedp.Run(ctx, emulation.SetUserAgentOverride(ua)) == nil {
		b.uaSet = true
	}
}

// PageSnapshot is what a page showed after loading.
type PageSnapshot struct {
	LandedURL       string
	Title           string
	HTML            string
	CaptchaBlocking bool
	CaptchaType     string
}

// Snapshot loads rawURL and returns what the page shows, filling nothing.
func (b *Browser) Snapshot(rawURL string) (*PageSnapshot, error) {
	ctx, cancel := context.WithTimeout(b.ctx, b.config.Timeout)
	defer cancel()
	b.matchUserAgent(ctx)
	if err := chromedp.Run(ctx, chromedp.Navigate(rawURL), chromedp.WaitReady("body")); err != nil {
		return nil, fmt.Errorf("load failed: %w", err)
	}
	// Results on these sites often arrive by script after the first paint.
	time.Sleep(4 * time.Second)
	snap := &PageSnapshot{}
	if c := b.detectCaptcha(ctx); c.Found && c.IsCaptchaBlocking() {
		snap.CaptchaBlocking, snap.CaptchaType = true, c.Type
	}
	if err := chromedp.Run(ctx,
		chromedp.Location(&snap.LandedURL),
		chromedp.Title(&snap.Title),
		chromedp.OuterHTML("html", &snap.HTML),
	); err != nil {
		return nil, fmt.Errorf("could not read the page: %w", err)
	}
	return snap, nil
}

// FillRemovalForm opens a site's removal page and fills it with only the given profile
// fields and listing link. The profile passed here should already be cut down to what the
// site needs; nothing outside it can be typed. It submits only when submit is true and no
// CAPTCHA is in the way (or, in visible mode, after the person has cleared it).
func (b *Browser) FillRemovalForm(rawURL, siteID string, fields *config.Profile, listingURL string, submit bool, allow func(string) bool) (*FormResult, error) {
	saved, savedURL := b.profile, b.listingURL
	b.profile, b.listingURL = fields, listingURL
	defer func() { b.profile, b.listingURL = saved, savedURL }()
	return b.NavigateAndFill(rawURL, siteID, submit, allow)
}
