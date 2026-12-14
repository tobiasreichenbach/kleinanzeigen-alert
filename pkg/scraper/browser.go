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
	"github.com/rs/zerolog/log"
)

// browserTimeout limits a whole page load in the remote browser, navigation and
// wait timeouts are parts of it, the rest is left for diagnostics.
const (
	browserTimeout  = 50 * time.Second
	navigateTimeout = 25 * time.Second
	waitTimeout     = 15 * time.Second
)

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

	// the first Run attaches the tab to tabCtx, later Runs may use shorter child contexts
	err := chromedp.Run(tabCtx, chromedp.ActionFunc(func(ctx context.Context) error {
		// headless Chrome announces itself as "HeadlessChrome" in the user agent
		_, _, _, ua, _, err := browser.GetVersion().Do(ctx)
		if err != nil {
			return err
		}
		return emulation.SetUserAgentOverride(strings.Replace(ua, "HeadlessChrome", "Chrome", 1)).
			WithAcceptLanguage("de-DE,de;q=0.9,en-US;q=0.8,en;q=0.7").
			Do(ctx)
	}))
	if err != nil {
		return "", fmt.Errorf("browser session: %w", err)
	}

	// Navigate waits for the load event, which slow third-party scripts can delay.
	// The results are usually there earlier, so a timeout here is not fatal.
	if err := runWithTimeout(tabCtx, navigateTimeout, chromedp.Navigate(link)); err != nil {
		log.Debug().Err(err).Msg("navigation did not finish, checking page anyway")
	}

	if err := runWithTimeout(tabCtx, waitTimeout, waitFor(waitSelector)); err != nil {
		return "", fmt.Errorf("%w (%s)", err, describePage(tabCtx))
	}

	var page string
	err = chromedp.Run(tabCtx, chromedp.Evaluate(`document.documentElement.outerHTML`, &page))
	return page, err
}

func runWithTimeout(ctx context.Context, timeout time.Duration, actions ...chromedp.Action) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return chromedp.Run(ctx, actions...)
}

// describePage summarises the open page for error logs, e.g. to see whether a
// captcha or block page was shown instead of the expected content.
func describePage(ctx context.Context) string {
	var info struct {
		Title string `json:"title"`
		Host  string `json:"host"`
		Path  string `json:"path"`
		Text  string `json:"text"`
	}
	err := chromedp.Run(ctx, chromedp.Evaluate(`({
		title: document.title,
		host: location.host,
		path: location.pathname,
		text: (document.body ? document.body.innerText : "").replace(/\s+/g, " ").trim().slice(0, 300)
	})`, &info))
	if err != nil {
		return "page info unavailable: " + err.Error()
	}
	return fmt.Sprintf("page title=%q url=%s%s text=%q", info.Title, info.Host, info.Path, info.Text)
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
