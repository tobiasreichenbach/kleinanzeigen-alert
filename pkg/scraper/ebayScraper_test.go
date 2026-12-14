package scraper

import (
	"strings"
	"testing"
)

// fixture modelled on the ebay.de search markup (su-item-card, December 2026)
const ebayFixture = `<html><body><div class="srp-river-results"><ul class="srp-results srp-list">
<li class="su-item-card s-item-card" data-viewport="x" data-listingid="2500219655424533"><div class="su-card-container">
<a class="su-link su-item-card__title" href="https://ebay.com/itm/123456"><span class="su-styled-text default clamped">Shop on eBay</span></a>
<span class="su-styled-text primary bold medium su-item-card__price">$20.00</span></div></li>
<li class="su-item-card s-item-card" id="item1" data-listingid="307335036768" data-item-pos="1"><div class="su-card-container">
<a class="image-treatment" href="https://www.ebay.de/itm/307335036768?_skw=fahrrad&amp;hash=abc"><img src="x"></a>
<div class="su-item-card__header"><a class="su-link su-item-card__title" href="https://www.ebay.de/itm/307335036768?_skw=fahrrad"><span class="su-styled-text default clamped"><!--F#f_0-->MANKIND Justice BMX &amp; Shadow<!--F/--></span></a></div>
<div class="su-item-card__subtitle"><span class="su-styled-text secondary small clamped">Gebraucht · Privat</span></div>
<div class="su-item-card__price-container"><span class="su-styled-text primary bold medium su-item-card__price">EUR 888,00</span></div>
<div class="su-card-container__attributes"><div class="su-card-container__attributes__primary"><span class="su-styled-text primary default">oder Preisvorschlag</span><span class="su-styled-text positive default">Vor 10 Min. eingestellt</span></div></div>
</div></li>
<li class="su-item-card s-item-card" id="item2" data-listingid="389012345678" data-item-pos="2"><div class="su-card-container">
<a class="su-link su-item-card__title" href="https://www.ebay.de/itm/prophete-rad/389012345678?x=1"><span class="su-styled-text default clamped">Prophete Damenrad</span></a>
<span class="su-styled-text primary bold medium su-item-card__price">EUR 120,00</span>
<div class="su-card-container__attributes__primary"><span class="su-styled-text primary default">Kostenlose Abholung: 20 km von 50667</span></div>
</div></li>
</ul></div></body></html>`

func TestParseEbayResults(t *testing.T) {
	ads, err := parseEbayResults(ebayFixture)
	if err != nil {
		t.Fatal(err)
	}
	if len(ads) != 2 {
		t.Fatalf("expected 2 ads, got %d: %+v", len(ads), ads)
	}

	a := ads[0]
	if a.ID != "307335036768" || a.Title != "MANKIND Justice BMX & Shadow" || a.Price != "EUR 888,00" ||
		a.Link != "https://www.ebay.de/itm/307335036768" || a.Location != "eBay" {
		t.Errorf("unexpected first ad: %+v", a)
	}

	b := ads[1]
	if b.ID != "389012345678" || b.Title != "Prophete Damenrad" || b.Location != "Kostenlose Abholung: 20 km von 50667" {
		t.Errorf("unexpected second ad: %+v", b)
	}
}

func TestParseEbayResultsBrokenPage(t *testing.T) {
	if _, err := parseEbayResults("<html>Error Page</html>"); err == nil {
		t.Error("expected error for page without results")
	}
}

func TestEbaySearchLink(t *testing.T) {
	max, min := 500, 100
	l := EbaySearchLink("rennrad carbon", "50667", 20, &max, &min)
	for _, want := range []string{"_nkw=rennrad+carbon", "_sop=10", "_stpos=50667", "_sadis=20", "_udhi=500", "_udlo=100"} {
		if !strings.Contains(l, want) {
			t.Errorf("%s missing in %s", want, l)
		}
	}
	if strings.Contains(EbaySearchLink("x", "", 20, nil, nil), "_stpos") {
		t.Error("no location expected without zip")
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
	if !strings.Contains(ebayNewestFirst("https://www.ebay.de/sch/i.html?_nkw=x&_sop=12"), "_sop=10") {
		t.Error("custom link should be sorted by newest")
	}
}
