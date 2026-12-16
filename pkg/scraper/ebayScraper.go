package scraper

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/ioutil"
	"net/http"
	neturl "net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

// eBay Browse API (https://developer.ebay.com/api-docs/buy/browse/overview.html).
// Credentials come from an eBay developer account (production keyset).
var (
	ebayAPIBase      = "https://api.ebay.com"
	ebayClientID     = strings.TrimSpace(os.Getenv("EBAY_CLIENT_ID"))
	ebayClientSecret = strings.TrimSpace(os.Getenv("EBAY_CLIENT_SECRET"))
)

const (
	ebayMarketplace = "EBAY_DE"
	ebayScope       = "https://api.ebay.com/oauth/api_scope"
	// one call costs the same for any page size, a big page also catches
	// listings that show up in the search index late
	ebayPageSize = 200
)

// ErrEbayNotConfigured is returned when EBAY_CLIENT_ID / EBAY_CLIENT_SECRET are missing
var ErrEbayNotConfigured = errors.New("ebay api credentials missing (EBAY_CLIENT_ID, EBAY_CLIENT_SECRET)")

// EbayConfigured reports whether eBay credentials are set
func EbayConfigured() bool {
	return ebayClientID != "" && ebayClientSecret != ""
}

// EbaySearch describes one eBay search
type EbaySearch struct {
	Term     string
	Zip      string // German postal code, empty for all of Germany
	Radius   int    // km around Zip, only items with local pickup
	MaxPrice *int
	MinPrice *int
}

// ParseEbayLink reads search term and filters from an ebay.de search link
// (_nkw, _udlo, _udhi, _stpos, _sadis).
func ParseEbayLink(link string) (EbaySearch, error) {
	if !CheckEbayUrl(link) {
		return EbaySearch{}, errors.New("no ebay.de search link")
	}
	u, _ := neturl.Parse(strings.TrimSpace(link))
	q := u.Query()

	s := EbaySearch{Term: strings.TrimSpace(q.Get("_nkw"))}
	if s.Term == "" {
		return s, errors.New("ebay link has no search term (_nkw)")
	}
	if v, err := strconv.Atoi(strings.Split(q.Get("_udhi"), ".")[0]); err == nil {
		s.MaxPrice = &v
	}
	if v, err := strconv.Atoi(strings.Split(q.Get("_udlo"), ".")[0]); err == nil {
		s.MinPrice = &v
	}
	if zip := q.Get("_stpos"); regexp.MustCompile(`^\d{5}$`).MatchString(zip) {
		s.Zip = zip
		s.Radius, _ = strconv.Atoi(q.Get("_sadis"))
	}
	return s, nil
}

// CheckEbayUrl checks if a link is an eBay.de search link
func CheckEbayUrl(untrimmed string) bool {
	u, err := neturl.Parse(strings.TrimSpace(untrimmed))
	if err != nil {
		return false
	}
	return u.Scheme == "https" && (u.Host == "www.ebay.de" || u.Host == "ebay.de") && strings.HasPrefix(u.Path, "/sch/")
}

// searchParams builds the query parameters of the Browse API search call
func (s EbaySearch) searchParams() neturl.Values {
	// without this filter the API leaves out most auctions
	filters := []string{"buyingOptions:{AUCTION|FIXED_PRICE}"}

	if s.MaxPrice != nil || s.MinPrice != nil {
		min, max := "", ""
		if s.MinPrice != nil {
			min = strconv.Itoa(*s.MinPrice)
		}
		if s.MaxPrice != nil {
			max = strconv.Itoa(*s.MaxPrice)
		}
		filters = append(filters, fmt.Sprintf("price:[%s..%s]", min, max), "priceCurrency:EUR")
	}

	if s.Zip != "" && s.Radius > 0 {
		// the API only offers a radius for items that can be picked up
		filters = append(filters,
			"deliveryOptions:{SELLER_ARRANGED_LOCAL_PICKUP}",
			"pickupCountry:DE",
			"pickupPostalCode:"+s.Zip,
			"pickupRadius:"+strconv.Itoa(s.Radius),
			"pickupRadiusUnit:km",
		)
	} else {
		filters = append(filters, "itemLocationCountry:DE")
	}

	v := neturl.Values{}
	v.Set("q", s.Term)
	v.Set("sort", "newlyListed")
	v.Set("limit", strconv.Itoa(ebayPageSize))
	v.Set("filter", strings.Join(filters, ","))
	return v
}

type ebayPrice struct {
	Value    string `json:"value"`
	Currency string `json:"currency"`
}

type ebayImage struct {
	ImageURL string `json:"imageUrl"`
}

// ebayImageSizeRe matches the size part of eBay image links, e.g. "/s-l225.jpg"
var ebayImageSizeRe = regexp.MustCompile(`/s-l\d+\.`)

type ebayCategory struct {
	CategoryID   string `json:"categoryId"`
	CategoryName string `json:"categoryName"`
}

// ebayExcludedCategoryWords marks categories whose listings are dropped, e.g.
// "Sport-Sammelkarten": searches for a club bring up lots of trading cards
// (Topps, Panini). Matched case-insensitively against all category names of
// an item (leaf and parents).
var ebayExcludedCategoryWords = []string{"sammelkarte", "trading card"}

// ebayCardTermWords: a search term containing one of these is about cards,
// so nothing is filtered for it
var ebayCardTermWords = []string{"karte", "card", "topps", "panini", "sammel"}

// excludedEbayCategory reports whether an item should be dropped because of
// its category. It errs on the side of keeping items: without categories, or
// when the search itself is about cards, nothing is dropped.
func excludedEbayCategory(term string, categories []ebayCategory) (bool, string) {
	t := strings.ToLower(term)
	for _, w := range ebayCardTermWords {
		if strings.Contains(t, w) {
			return false, ""
		}
	}
	for _, c := range categories {
		name := strings.ToLower(c.CategoryName)
		for _, w := range ebayExcludedCategoryWords {
			if strings.Contains(name, w) {
				return true, c.CategoryName
			}
		}
	}
	return false, ""
}

type ebaySearchResponse struct {
	ItemSummaries []struct {
		ItemID       string         `json:"itemId"`
		Categories   []ebayCategory `json:"categories"`
		LegacyItemID string         `json:"legacyItemId"`
		Title        string         `json:"title"`
		ItemWebURL   string         `json:"itemWebUrl"`
		Price        *ebayPrice     `json:"price"`
		Created      time.Time      `json:"itemCreationDate"`
		Image        *ebayImage     `json:"image"`
		Thumbnails   []ebayImage    `json:"thumbnailImages"`
		ItemLocation struct {
			PostalCode string `json:"postalCode"`
			City       string `json:"city"`
			Country    string `json:"country"`
		} `json:"itemLocation"`
	} `json:"itemSummaries"`
}

// GetEbayAds returns the newest listings for an eBay search
func GetEbayAds(s EbaySearch) ([]Ad, error) {
	if !EbayConfigured() {
		return nil, ErrEbayNotConfigured
	}

	token, err := ebayTokens.get()
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequest(http.MethodGet, ebayAPIBase+"/buy/browse/v1/item_summary/search?"+s.searchParams().Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-EBAY-C-MARKETPLACE-ID", ebayMarketplace)
	req.Header.Set("Accept", "application/json")

	body, status, err := doEbayRequest(req)
	if err != nil {
		return nil, err
	}
	if status == http.StatusUnauthorized {
		ebayTokens.invalidate()
	}
	if status != http.StatusOK {
		log.Error().Int("status", status).Str("body", truncate(body, 500)).Str("term", s.Term).Msg("ebay search failed")
		return nil, fmt.Errorf("ebay search: status %d", status)
	}

	var res ebaySearchResponse
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, fmt.Errorf("ebay search: %w", err)
	}

	ads := make([]Ad, 0, len(res.ItemSummaries))
	for _, it := range res.ItemSummaries {
		id := it.LegacyItemID
		if id == "" {
			// itemId looks like "v1|123456789012|0"
			parts := strings.Split(it.ItemID, "|")
			if len(parts) > 1 {
				id = parts[1]
			} else {
				id = it.ItemID
			}
		}
		if id == "" {
			continue
		}
		if skip, category := excludedEbayCategory(s.Term, it.Categories); skip {
			log.Debug().Str("term", s.Term).Str("id", id).Str("title", it.Title).Str("category", category).Msg("skipping ebay ad in excluded category")
			continue
		}

		link := it.ItemWebURL
		if _, err := strconv.ParseInt(id, 10, 64); err == nil {
			link = "https://www.ebay.de/itm/" + id
		}

		ads = append(ads, Ad{
			ID:       id,
			Title:    it.Title,
			Link:     link,
			Price:    formatEbayPrice(it.Price),
			ImageURL: ebayImageURL(it.Image, it.Thumbnails),
			Listed:   it.Created,
			Location: strings.TrimSpace(it.ItemLocation.PostalCode + " " + it.ItemLocation.City),
		})
		if ads[len(ads)-1].Location == "" {
			ads[len(ads)-1].Location = it.ItemLocation.Country
		}
	}

	log.Debug().Str("term", s.Term).Int("number_of_ads", len(ads)).Msg("fetched ebay ads")
	return ads, nil
}

// ebayImageURL picks the main picture in a size that suits Telegram (500px)
func ebayImageURL(image *ebayImage, thumbnails []ebayImage) string {
	url := ""
	if image != nil && image.ImageURL != "" {
		url = image.ImageURL
	} else if len(thumbnails) > 0 {
		url = thumbnails[0].ImageURL
	}
	return ebayImageSizeRe.ReplaceAllString(url, "/s-l500.")
}

// formatEbayPrice turns {"value":"1234.50","currency":"EUR"} into "1234,50 €"
func formatEbayPrice(p *ebayPrice) string {
	if p == nil || p.Value == "" {
		return ""
	}
	value := strings.Replace(p.Value, ".", ",", 1)
	if p.Currency == "EUR" || p.Currency == "" {
		return value + " €"
	}
	return value + " " + p.Currency
}

// ebayTokenCache holds the application access token (valid about 2 hours)
type ebayTokenCache struct {
	mu      sync.Mutex
	token   string
	expires time.Time
}

var ebayTokens = &ebayTokenCache{}

func (c *ebayTokenCache) invalidate() {
	c.mu.Lock()
	c.token = ""
	c.mu.Unlock()
}

func (c *ebayTokenCache) get() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.token != "" && time.Now().Before(c.expires) {
		return c.token, nil
	}

	form := neturl.Values{}
	form.Set("grant_type", "client_credentials")
	form.Set("scope", ebayScope)

	req, err := http.NewRequest(http.MethodPost, ebayAPIBase+"/identity/v1/oauth2/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.SetBasicAuth(ebayClientID, ebayClientSecret)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	body, status, err := doEbayRequest(req)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		// the body only holds an error description, no credentials
		log.Error().Int("status", status).Str("body", truncate(body, 300)).Msg("could not get ebay access token, check EBAY_CLIENT_ID / EBAY_CLIENT_SECRET")
		return "", fmt.Errorf("ebay token: status %d", status)
	}

	var res struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &res); err != nil || res.AccessToken == "" {
		return "", errors.New("ebay token: unexpected response")
	}
	if res.ExpiresIn <= 0 {
		res.ExpiresIn = 3600
	}

	c.token = res.AccessToken
	// renew a few minutes early
	c.expires = time.Now().Add(time.Duration(res.ExpiresIn)*time.Second - 5*time.Minute)
	log.Info().Int("expires_in", res.ExpiresIn).Msg("got new ebay access token")
	return c.token, nil
}

func doEbayRequest(req *http.Request) ([]byte, int, error) {
	client := http.Client{Timeout: 15 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()

	body, err := ioutil.ReadAll(res.Body)
	return body, res.StatusCode, err
}

func truncate(b []byte, n int) string {
	if len(b) > n {
		return string(b[:n]) + "…"
	}
	return string(b)
}
