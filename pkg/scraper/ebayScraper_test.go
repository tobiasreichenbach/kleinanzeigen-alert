package scraper

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func intPtr(i int) *int { return &i }

func TestSearchParams(t *testing.T) {
	p := EbaySearch{Term: "rennrad carbon", Zip: "79098", Radius: 30, MaxPrice: intPtr(500), MinPrice: intPtr(100)}.searchParams()
	if p.Get("q") != "rennrad carbon" || p.Get("sort") != "newlyListed" {
		t.Errorf("unexpected params %v", p)
	}
	want := "buyingOptions:{AUCTION|FIXED_PRICE},price:[100..500],priceCurrency:EUR,deliveryOptions:{SELLER_ARRANGED_LOCAL_PICKUP},pickupCountry:DE,pickupPostalCode:79098,pickupRadius:30,pickupRadiusUnit:km"
	if p.Get("filter") != want {
		t.Errorf("filter\n got %s\nwant %s", p.Get("filter"), want)
	}

	p = EbaySearch{Term: "x", MaxPrice: intPtr(50)}.searchParams()
	if p.Get("filter") != "buyingOptions:{AUCTION|FIXED_PRICE},price:[..50],priceCurrency:EUR,itemLocationCountry:DE" {
		t.Errorf("unexpected filter %s", p.Get("filter"))
	}

	p = EbaySearch{Term: "x"}.searchParams()
	if p.Get("filter") != "buyingOptions:{AUCTION|FIXED_PRICE},itemLocationCountry:DE" {
		t.Errorf("unexpected filter %s", p.Get("filter"))
	}
}

func TestParseEbayLink(t *testing.T) {
	s, err := ParseEbayLink("https://www.ebay.de/sch/i.html?_nkw=sc+freiburg&_udlo=10&_udhi=99.50&_stpos=79098&_sadis=25&_sop=10")
	if err != nil {
		t.Fatal(err)
	}
	if s.Term != "sc freiburg" || *s.MinPrice != 10 || *s.MaxPrice != 99 || s.Zip != "79098" || s.Radius != 25 {
		t.Errorf("unexpected search %+v", s)
	}

	if _, err := ParseEbayLink("https://www.ebay.de/sch/i.html?_sop=10"); err == nil {
		t.Error("expected error without search term")
	}
	if _, err := ParseEbayLink("https://www.kleinanzeigen.de/s-fahrrad/k0"); err == nil {
		t.Error("expected error for non-ebay link")
	}
}

func TestCheckEbayUrl(t *testing.T) {
	cases := map[string]bool{
		"https://www.ebay.de/sch/i.html?_nkw=fahrrad": true,
		" https://ebay.de/sch/i.html?_nkw=x ":         true,
		"https://www.ebay.de/itm/123":                 false,
		"https://www.ebay.com/sch/i.html?_nkw=x":      false,
		"https://www.kleinanzeigen.de/s-fahrrad/k0":   false,
	}
	for in, want := range cases {
		if got := CheckEbayUrl(in); got != want {
			t.Errorf("CheckEbayUrl(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestGetEbayAds(t *testing.T) {
	tokenCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/identity/v1/oauth2/token":
			tokenCalls++
			user, pass, ok := r.BasicAuth()
			r.ParseForm()
			if !ok || user != "id" || pass != "secret" || r.Form.Get("grant_type") != "client_credentials" || r.Form.Get("scope") != ebayScope {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			fmt.Fprint(w, `{"access_token":"tok","expires_in":7200,"token_type":"Application Access Token"}`)
		case "/buy/browse/v1/item_summary/search":
			if r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get("X-EBAY-C-MARKETPLACE-ID") != "EBAY_DE" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.URL.Query().Get("q") != "sc freiburg" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, `{"total":2,"itemSummaries":[
				{"itemId":"v1|307335036768|0","legacyItemId":"307335036768","title":"SC Freiburg Trikot",
				 "price":{"value":"49.90","currency":"EUR"},"itemWebUrl":"https://www.ebay.de/itm/307335036768?hash=x",
				 "image":{"imageUrl":"https://i.ebayimg.com/images/g/abc/s-l225.jpg"},
				 "itemCreationDate":"2026-12-16T13:37:40.000Z",
				 "itemLocation":{"postalCode":"79098","city":"Freiburg","country":"DE"}},
				{"itemId":"v1|389012345678|0","title":"SC Freiburg Schal",
				 "price":{"value":"10.00","currency":"EUR"},"itemLocation":{"country":"DE"},
				 "thumbnailImages":[{"imageUrl":"https://i.ebayimg.com/images/g/def/s-l1600.jpg"}]},
				{"itemId":"v1|111111111111|0","title":"Topps Bundesliga 2025 SC Freiburg Grifo",
				 "price":{"value":"1.50","currency":"EUR"},"itemLocation":{"country":"DE"},
				 "categories":[{"categoryId":"261328","categoryName":"Sport-Sammelkarten Einzelkarten"},{"categoryId":"212","categoryName":"Sport-Sammelkarten"}]}
			]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	oldBase, oldID, oldSecret := ebayAPIBase, ebayClientID, ebayClientSecret
	ebayAPIBase, ebayClientID, ebayClientSecret = srv.URL, "id", "secret"
	ebayTokens = &ebayTokenCache{}
	defer func() { ebayAPIBase, ebayClientID, ebayClientSecret = oldBase, oldID, oldSecret }()

	for i := 0; i < 2; i++ {
		ads, err := GetEbayAds(EbaySearch{Term: "sc freiburg"})
		if err != nil {
			t.Fatal(err)
		}
		if len(ads) != 2 {
			t.Fatalf("expected 2 ads, got %+v", ads)
		}
		a, b := ads[0], ads[1]
		if a.ID != "307335036768" || a.Title != "SC Freiburg Trikot" || a.Price != "49,90 €" ||
			a.Link != "https://www.ebay.de/itm/307335036768" || a.Location != "79098 Freiburg" ||
			a.ImageURL != "https://i.ebayimg.com/images/g/abc/s-l500.jpg" ||
			a.Listed.Format(time.RFC3339) != "2026-12-16T13:37:40Z" {
			t.Errorf("unexpected first ad %+v", a)
		}
		if b.ID != "389012345678" || b.Location != "DE" || b.Link != "https://www.ebay.de/itm/389012345678" ||
			b.ImageURL != "https://i.ebayimg.com/images/g/def/s-l500.jpg" {
			t.Errorf("unexpected second ad %+v", b)
		}
	}
	if tokenCalls != 1 {
		t.Errorf("token should be cached, got %d token calls", tokenCalls)
	}

	ebayClientSecret = "wrong"
	ebayTokens = &ebayTokenCache{}
	if _, err := GetEbayAds(EbaySearch{Term: "sc freiburg"}); err == nil {
		t.Error("expected error with wrong credentials")
	}

	ebayClientID = ""
	if _, err := GetEbayAds(EbaySearch{Term: "x"}); err != ErrEbayNotConfigured {
		t.Errorf("expected ErrEbayNotConfigured, got %v", err)
	}
}

func TestExcludedEbayCategory(t *testing.T) {
	cards := []ebayCategory{{CategoryID: "261328", CategoryName: "Einzelkarten"}, {CategoryID: "212", CategoryName: "Sport-Sammelkarten"}}
	shirt := []ebayCategory{{CategoryID: "1", CategoryName: "Fußball-Fanartikel"}}

	if skip, _ := excludedEbayCategory("sc freiburg", cards); !skip {
		t.Error("trading cards should be skipped")
	}
	if skip, _ := excludedEbayCategory("sc freiburg", shirt); skip {
		t.Error("other categories must be kept")
	}
	if skip, _ := excludedEbayCategory("sc freiburg", nil); skip {
		t.Error("items without categories must be kept")
	}
	if skip, _ := excludedEbayCategory("Topps SC Freiburg", cards); skip {
		t.Error("card searches must not be filtered")
	}
}
