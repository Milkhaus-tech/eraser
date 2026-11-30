//go:build browser

package browser

import (
	"net/url"
	"testing"
	"time"

	"github.com/eraser-privacy/eraser/internal/config"
)

// TestSmokeRealChrome drives the installed Chrome through Snapshot and a form fill, with
// no network. It is what catches a chromedp release that no longer speaks to the Chrome
// on the machine (the cause of every form failing in 2026). Run with -tags browser.
func TestSmokeRealChrome(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Timeout = 45 * time.Second
	b, err := New(cfg, &config.Profile{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	page := "data:text/html," + url.PathEscape(`<html><head><title>Smoke</title></head><body>
		<form onsubmit="document.title='sent:'+document.getElementById('email').value+'|'+document.getElementById('link').value;return false;">
		<input id="email" name="email" type="email"><input id="link" name="profile_url" type="text">
		<input id="phone" name="phone" type="tel">
		<button type="submit">Submit</button></form></body></html>`)
	snap, err := b.Snapshot(page)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if snap.Title != "Smoke" || snap.CaptchaBlocking {
		t.Fatalf("snapshot = %q captcha=%v", snap.Title, snap.CaptchaBlocking)
	}
	res, err := b.FillRemovalForm(page, "smoke", &config.Profile{Email: "a@b.test"}, "https://example.test/p/1", true, nil)
	if err != nil {
		t.Fatalf("fill: %v", err)
	}
	if !res.SubmitAttempted {
		t.Fatalf("not submitted: %+v", res)
	}
	for _, f := range res.FieldsFilled {
		if f == "phone" {
			t.Fatal("phone was filled from an empty profile")
		}
	}
}
