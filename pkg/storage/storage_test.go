package storage

import (
	"testing"
	"time"

	"github.com/danielstefank/kleinanzeigen-alert/pkg/scraper"
)

func TestOnlyListedSince(t *testing.T) {
	created := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	ads := []scraper.Ad{
		{ID: "old", Listed: created.Add(-time.Hour)},
		{ID: "new", Listed: created.Add(time.Minute)},
		{ID: "same", Listed: created},
		{ID: "unknown"}, // kleinanzeigen ads have no listing time
	}

	got := onlyListedSince(ads, created)
	ids := []string{}
	for _, a := range got {
		ids = append(ids, a.ID)
	}
	if len(ids) != 3 || ids[0] != "new" || ids[1] != "same" || ids[2] != "unknown" {
		t.Errorf("unexpected ads %v", ids)
	}
}
