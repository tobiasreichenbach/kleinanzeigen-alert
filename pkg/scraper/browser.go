package scraper

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"
)

// browserTimeout limits one page load in the remote browser
const browserTimeout = 40 * time.Second

// browserWSURL is the CDP websocket of a remote Chrome, e.g. browserless:
// ws://browserless:3000?token=secret. Empty disables the browser.
var browserWSURL = strings.TrimSpace(os.Getenv("BROWSER_WS_URL"))

// useBrowser reports whether pages should be loaded with the remote browser
func useBrowser() bool {
	return browserWSURL != ""
}

// fetchWithBrowser opens link in a fresh session of the remote browser, waits
// until waitSelector is present and returns the rendered HTML.
func fetchWithBrowser(link string, waitSelector string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), browserTimeout)
	defer cancel()

	// NoModifyURL: connect to the websocket directly instead of asking /json/version
	allocCtx, cancelAlloc := chromedp.NewRemoteAllocator(ctx, browserWSURL, chromedp.NoModifyURL)
	defer cancelAlloc()

	tabCtx, cancelTab := chromedp.NewContext(allocCtx)
	defer cancelTab()

	var page string
	err := chromedp.Run(tabCtx,
		chromedp.ActionFunc(func(ctx context.Context) error {
			// headless Chrome announces itself as "HeadlessChrome" in the user agent
			_, _, _, ua, _, err := browser.GetVersion().Do(ctx)
			if err != nil {
				return err
			}
			return emulation.SetUserAgentOverride(strings.Replace(ua, "HeadlessChrome", "Chrome", 1)).
				WithAcceptLanguage("de-DE,de;q=0.9,en-US;q=0.8,en;q=0.7").
				Do(ctx)
		}),
		chromedp.Navigate(link),
		waitFor(waitSelector),
		chromedp.Evaluate(`document.documentElement.outerHTML`, &page),
	)

	return page, err
}

// waitFor polls until an element matching the CSS selector (comma lists allowed)
// exists in the page. It stops when ctx ends.
func waitFor(selector string) chromedp.Action {
	sel, _ := json.Marshal(selector)
	expr := fmt.Sprintf(`document.querySelector(%s) !== null`, sel)

	return chromedp.ActionFunc(func(ctx context.Context) error {
		for {
			var found bool
			if err := chromedp.Evaluate(expr, &found).Do(ctx); err != nil {
				return err
			}
			if found {
				return nil
			}
			select {
			case <-ctx.Done():
				return fmt.Errorf("waiting for %s: %w", selector, ctx.Err())
			case <-time.After(300 * time.Millisecond):
			}
		}
	})
}
