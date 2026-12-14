package scraper

import (
	"errors"
	"fmt"
	"html"
	"io/ioutil"
	"net/http"
	neturl "net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
)

const ebaySearchURL = "https://www.ebay.de/sch/i.html"

var (
	ebayCommentRe  = regexp.MustCompile(`(?s)<!--.*?-->`)
	ebayItemStart  = regexp.MustCompile(`<li[^>]*\bdata-listingid="`)
	ebayItemLinkRe = regexp.MustCompile(`https://www\.ebay\.de/itm/(?:[^"/?]+/)?(\d{9,})`)
	ebayTitleRe    = regexp.MustCompile(`(?s)class="[^"]*(?:su-item-card__title|s-item__title|s-card__title)[^"]*"[^>]*>(.*?)</(?:a|div|h3)>`)
	ebayPriceRe    = regexp.MustCompile(`(?s)class="[^"]*(?:su-item-card__price|s-item__price|s-card__price)[^"]*"[^>]*>(.*?)</span>`)
	ebayLocationRe = regexp.MustCompile(`(?s)class="[^"]*s-item__location[^"]*"[^>]*>(.*?)</span>`)
	ebaySpanTextRe = regexp.MustCompile(`(?s)<span[^>]*>([^<]*)</span>`)
	ebayTagRe      = regexp.MustCompile(`<[^>]+>`)
	ebaySpaceRe    = regexp.MustCompile(`\s+`)
)

// EbaySearchLink builds the eBay search link for a query, newest listings first.
// zip and radius are optional (empty zip searches all of Germany).
func EbaySearchLink(term string, zip string, radius int, maxPrice *int, minPrice *int) string {
	v := neturl.Values{}
	v.Set("_nkw", strings.TrimSpace(term))
	v.Set("_sop", "10") // newly listed first
	v.Set("_ipg", "60")
	if zip != "" {
		v.Set("_stpos", zip)
		if radius > 0 {
			v.Set("_sadis", strconv.Itoa(radius))
		}
	}
	if maxPrice != nil {
		v.Set("_udhi", strconv.Itoa(*maxPrice))
	}
	if minPrice != nil {
		v.Set("_udlo", strconv.Itoa(*minPrice))
	}
	return ebaySearchURL + "?" + v.Encode()
}

// CheckEbayUrl checks if a link is an eBay.de search link
func CheckEbayUrl(untrimmed string) bool {
	u, err := neturl.Parse(strings.TrimSpace(untrimmed))
	if err != nil {
		return false
	}
	return u.Scheme == "https" && (u.Host == "www.ebay.de" || u.Host == "ebay.de") && strings.HasPrefix(u.Path, "/sch/")
}

// ebayNewestFirst makes sure a custom eBay search link is sorted by newest listings,
// otherwise new ads would rarely show up on the first page.
func ebayNewestFirst(link string) string {
	u, err := neturl.Parse(strings.TrimSpace(link))
	if err != nil {
		return link
	}
	q := u.Query()
	q.Set("_sop", "10")
	u.RawQuery = q.Encode()
	return u.String()
}

// GetEbayAds fetches the first result page of an eBay search. With BROWSER_WS_URL
// set the page is loaded in a remote Chrome, otherwise with a plain HTTP request.
func GetEbayAds(link string) ([]Ad, error) {
	log.Debug().Bool("browser", useBrowser()).Msg("scraping ebay for ads")

	link = ebayNewestFirst(link)

	var page string
	var err error
	if useBrowser() {
		page, err = fetchWithBrowser(link, "li[data-listingid], .srp-results")
	} else {
		page, err = fetchEbayHTTP(link)
	}
	if err != nil {
		log.Error().Err(err).Bool("browser", useBrowser()).Msg("error while scraping ebay")
		return nil, err
	}

	ads, err := parseEbayResults(page)
	if err != nil {
		log.Error().Err(err).Msg("could not parse ebay search result, page format might have changed or request was blocked")
		return nil, err
	}

	log.Debug().Int("number_of_ads", len(ads)).Msg("scraped ebay ads")
	return ads, nil
}

func fetchEbayHTTP(link string) (string, error) {
	client := http.Client{Timeout: 15 * time.Second}
	req, err := http.NewRequest(http.MethodGet, link, nil)
	if err != nil {
		return "", err
	}
	setBrowserHeaders(req, false)

	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("unexpected status %s", res.Status)
	}

	body, err := ioutil.ReadAll(res.Body)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// parseEbayResults extracts the listings of an eBay search result page.
func parseEbayResults(page string) ([]Ad, error) {
	page = ebayCommentRe.ReplaceAllString(page, "")

	starts := ebayItemStart.FindAllStringIndex(page, -1)
	if len(starts) == 0 {
		if strings.Contains(page, "srp-results") {
			// valid page without any results
			return []Ad{}, nil
		}
		return nil, errors.New("no result list found")
	}

	ads := make([]Ad, 0, len(starts))
	seen := map[string]bool{}

	for i, s := range starts {
		end := len(page)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		item := page[s[0]:end]

		// placeholder / ad cards don't link to an ebay.de item
		m := ebayItemLinkRe.FindStringSubmatch(item)
		if m == nil || seen[m[1]] {
			continue
		}
		id := m[1]
		seen[id] = true

		title := ebayText(ebayTitleRe, item)
		title = strings.TrimPrefix(title, "Neues Angebot")
		title = strings.TrimSpace(title)
		if title == "" || title == "Shop on eBay" {
			continue
		}

		ads = append(ads, Ad{
			ID:       id,
			Title:    title,
			Link:     "https://www.ebay.de/itm/" + id,
			Price:    ebayText(ebayPriceRe, item),
			Location: ebayLocation(item),
		})
	}

	return ads, nil
}

func ebayLocation(item string) string {
	if loc := ebayText(ebayLocationRe, item); loc != "" {
		return loc
	}
	for _, m := range ebaySpanTextRe.FindAllStringSubmatch(item, -1) {
		t := cleanText(m[1])
		if strings.Contains(t, "Abholung") || strings.HasPrefix(t, "aus ") {
			return t
		}
	}
	return "eBay"
}

func ebayText(re *regexp.Regexp, s string) string {
	m := re.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	return cleanText(m[1])
}

func cleanText(s string) string {
	s = ebayTagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return strings.TrimSpace(ebaySpaceRe.ReplaceAllString(s, " "))
}
