package storage

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/danielstefank/kleinanzeigen-alert/pkg/model"
	"github.com/danielstefank/kleinanzeigen-alert/pkg/scraper"
	"github.com/jinzhu/gorm"

	// import for the database driver
	_ "github.com/jinzhu/gorm/dialects/sqlite"
)

// Storage is the main storage medium
type Storage struct {
	db *gorm.DB

	ebayMu        sync.Mutex
	ebayLastFetch map[uint]time.Time
}

// ebayDailyBudget is how many Browse API calls the polling may use per day.
// eBay grants 5000, the rest is left for new searches and retries.
const ebayDailyBudget = 4500

// ebayMinInterval is the shortest pause between two fetches of one eBay search
const ebayMinInterval = 45 * time.Second

// NewStorage creates a new Storage
func NewStorage() *Storage {
	s := new(Storage)
	s.ebayLastFetch = map[uint]time.Time{}
	dbPath := os.Getenv("DB_PATH")
	if dbPath == "" {
		dbPath = "/tmp/alert.db"
	}

	db, err := gorm.Open("sqlite3", dbPath)

	if err != nil {
		log.Panic().Err(err).Msg("sqlite3 database could not be created")
	}

	log.Info().Str("path", dbPath).Msg("database was created")

	db.AutoMigrate(&model.Query{})
	db.AutoMigrate(&model.Ad{})

	s.db = db
	return s
}

func (s *Storage) GetUniqueChatIDs() []int64 {
	chatIDs := make([]int64, 0, 0)
	err := s.db.Table("queries").Select("chat_id").Group("chat_id").Pluck("chat_id", &chatIDs).Error

	if err != nil {
		log.Error().Err(err).Msg("could not get unique chat ids")
	}

	return chatIDs
}

// CloseDB closes the created tb connection
func (s *Storage) CloseDB() {
	log.Info().Msg("closing database")
	s.db.Close()
}

// AddNewQuery adds a new query to the db
func (s *Storage) AddNewQuery(term string, city string, radius int, price *int, minPrice *int, chatID int64) (*model.Query, error) {
	cityID, cityName, err := scraper.FindCityID(city)

	if err != nil {
		return nil, errors.New("could not find city id")
	}

	query := model.Query{ChatID: chatID, Term: term, Radius: radius, City: cityID, CityName: cityName, MaxPrice: price, MinPrice: minPrice}

	//s.db.NewRecord(query)

	err = s.db.Create(&query).Error

	if err != nil {
		log.Error().Err(err).Msg("could not create query")
		return nil, errors.New("could not create query")
	}

	latestAds, err := scraper.GetAds(1, term, cityID, radius, price, minPrice, nil)

	if err != nil {
		return nil, errors.New("could not get latest ads")
	}

	err = s.storeLatestAds(latestAds, query.ID)

	if err != nil {
		log.Error().Err(err).Msg("could not store latest ads")
		return nil, errors.New("could not store latest ads")
	}

	return &query, nil
}

var zipRe = regexp.MustCompile(`^\d{5}$`)

// ErrInvalidLocation is returned for eBay searches whose location is no postal code
var ErrInvalidLocation = errors.New("ebay location must be a postal code or Deutschland")

// AddNewEbayQuery adds a new eBay search. location must be a German postal code
// or "Deutschland" (searches everywhere).
func (s *Storage) AddNewEbayQuery(term string, location string, radius int, price *int, minPrice *int, chatID int64) (*model.Query, error) {
	term = strings.TrimSpace(term)
	if term == "" {
		return nil, errors.New("empty search term")
	}

	zip := strings.TrimSpace(location)
	cityName := zip
	switch strings.ToLower(zip) {
	case "", "deutschland", "ganz deutschland", "de", "0", "alle", "überall":
		zip, cityName = "", "Deutschland"
	default:
		if !zipRe.MatchString(zip) {
			return nil, ErrInvalidLocation
		}
	}

	query := model.Query{ChatID: chatID, Term: term, Radius: radius, CityName: cityName, MaxPrice: price, MinPrice: minPrice, Platform: model.PlatformEbay}
	latestAds, err := scraper.GetEbayAds(scraper.EbaySearch{Term: term, Zip: zip, Radius: radius, MaxPrice: price, MinPrice: minPrice})
	if err != nil {
		return nil, fmt.Errorf("could not get latest ads: %w", err)
	}

	return s.createWithAds(&query, latestAds)
}

func (s *Storage) AddNewQueryViaLink(link string, chatID int64) (*model.Query, error) {
	link = strings.TrimSpace(link)

	var query model.Query
	var latestAds []scraper.Ad
	var err error

	switch {
	case link != "" && scraper.CheckUrl(link):
		query = model.Query{ChatID: chatID, CustomLink: &link}
		latestAds, err = scraper.GetAds(1, "", 0, 0, nil, nil, &link)
	case link != "" && scraper.CheckEbayUrl(link):
		var search scraper.EbaySearch
		search, err = scraper.ParseEbayLink(link)
		if err != nil {
			return nil, err
		}
		query = model.Query{ChatID: chatID, CustomLink: &link, Platform: model.PlatformEbay}
		latestAds, err = scraper.GetEbayAds(search)
	default:
		return nil, errors.New("invalid link")
	}

	if err != nil {
		return nil, fmt.Errorf("could not get latest ads: %w", err)
	}

	return s.createWithAds(&query, latestAds)
}

// createWithAds stores a query together with its current ads, so only ads that
// appear later are sent to the user.
func (s *Storage) createWithAds(query *model.Query, ads []scraper.Ad) (*model.Query, error) {
	if err := s.db.Create(query).Error; err != nil {
		log.Error().Err(err).Msg("could not create query")
		return nil, errors.New("could not create query")
	}

	err := s.storeLatestAds(ads, query.ID)

	if err != nil {
		log.Error().Err(err).Msg("could not store latest ads")
		return nil, errors.New("could not store latest ads")
	}

	return query, nil
}

// GetQueries gets all the queries from the db
func (s *Storage) GetQueries() []model.Query {
	queries := make([]model.Query, 0, 0)
	err := s.db.Find(&queries).Error

	if err != nil {
		log.Error().Err(err).Msg("could not get queries")
		return queries
	}

	return queries
}

// ListForChatID gets all the queries for specified chatId
func (s *Storage) ListForChatID(chatID int64) []model.Query {
	queries := make([]model.Query, 0, 0)
	err := s.db.Where(&model.Query{ChatID: chatID}).Find(&queries).Error

	if err != nil {
		log.Error().Err(err).Msg("could not get queries for a specific chat id")
		return queries
	}

	return queries
}

// FindQueryByID find a query by the given id
func (s *Storage) FindQueryByID(id uint) *model.Query {
	q := model.Query{}
	err := s.db.Where("id = ?", id).First(&q).Error

	if err != nil {
		log.Error().Err(err).Msg("could not get a query by id")
		return &q
	}

	return &q
}

// RemoveByID removes a query by id
func (s *Storage) RemoveByID(id uint, chatID int64) *model.Query {
	q := s.FindQueryByID(id)

	if q.ChatID != chatID {
		return nil
	}

	s.db.Delete(q)

	return q
}

// SetFailedState sets the failed state of a query
func (s *Storage) UpdateQuery(id uint, state bool) *model.Query {
	q := s.FindQueryByID(id)

	q.FailedPreviously = state

	s.db.Save(q)

	return q
}

// RemoveByChatID removes all queries for a chat id
func (s *Storage) RemoveByChatID(chatID int64) (int, error) {
	trx := s.db.Where(&model.Query{ChatID: chatID}).Delete(&model.Query{})

	return int(trx.RowsAffected), trx.Error
}

// GetLatest fetches the latest ads from kleinanzeigen. All ads where the id is not in the db is returned and the db is updated with the latest ads
func (s *Storage) GetLatest(id uint) ([]scraper.Ad, error) {
	q := s.FindQueryByID(id)

	if q == nil {
		return make([]scraper.Ad, 0, 0), nil
	}

	var latest []scraper.Ad
	var err error
	if q.IsEbay() {
		// without credentials eBay searches are paused, not failed (failed ones get deleted)
		if !scraper.EbayConfigured() || !s.ebayDue(q.ID) {
			return []scraper.Ad{}, nil
		}

		search := scraper.EbaySearch{Term: q.Term, Zip: ebayZip(q), Radius: q.Radius, MaxPrice: q.MaxPrice, MinPrice: q.MinPrice}
		if q.CustomLink != nil {
			search, err = scraper.ParseEbayLink(*q.CustomLink)
		}
		if err == nil {
			latest, err = scraper.GetEbayAds(search)
		}
	} else {
		latest, err = scraper.GetAds(1, q.Term, q.City, q.Radius, q.MaxPrice, q.MinPrice, q.CustomLink)
	}

	if err != nil {
		return nil, errors.New("could not get latest ads")
	}

	diff := s.findDiff(latest, q.ID)

	s.storeLatestAds(diff, q.ID)
	return onlyListedSince(diff, q.CreatedAt), nil
}

// onlyListedSince drops ads listed before the query existed. eBay's search can
// return older listings that were not on the result page before (e.g. when the
// filters change), those are stored as seen but not sent.
func onlyListedSince(ads []scraper.Ad, since time.Time) []scraper.Ad {
	result := make([]scraper.Ad, 0, len(ads))
	for _, ad := range ads {
		if ad.Listed.IsZero() || !ad.Listed.Before(since) {
			result = append(result, ad)
		}
	}
	return result
}

// ebayDue reports whether an eBay search should be fetched now. The interval grows
// with the number of eBay searches so all of them together stay within the
// daily API budget, e.g. 3 searches: every 58s, 10 searches: every 3.2 min.
func (s *Storage) ebayDue(id uint) bool {
	var count int
	s.db.Model(&model.Query{}).Where("platform = ?", model.PlatformEbay).Count(&count)

	interval := time.Duration(count) * 24 * time.Hour / ebayDailyBudget
	if interval < ebayMinInterval {
		interval = ebayMinInterval
	}

	s.ebayMu.Lock()
	defer s.ebayMu.Unlock()

	if last, ok := s.ebayLastFetch[id]; ok && time.Since(last) < interval {
		return false
	}
	s.ebayLastFetch[id] = time.Now()
	return true
}

// ebayZip returns the postal code of an eBay query, empty for all of Germany
func ebayZip(q *model.Query) string {
	if zipRe.MatchString(q.CityName) {
		return q.CityName
	}
	return ""
}

// DeleteOlderAds deletes all ads older that 7 days
func (s *Storage) DeleteOlderAds() (int64, error) {
	trx := s.db.Where("created_at < ?", time.Now().AddDate(0, 0, -7)).Delete(model.Ad{})
	if trx.Error != nil {
		return 0, trx.Error
	}
	return trx.RowsAffected, nil
}

func (s *Storage) storeLatestAds(ads []scraper.Ad, qID uint) error {
	for _, item := range ads {
		ad := model.Ad{EbayID: item.ID, QueryID: qID, Location: item.Location}
		s.db.NewRecord(&ad)
		err := s.db.Create(&ad).Error
		if err != nil {
			return err
		}
	}

	return nil
}

func (s *Storage) findDiff(current []scraper.Ad, qID uint) []scraper.Ad {
	newAds := make([]scraper.Ad, 0, 0)
	for _, s1 := range current {
		q := model.Ad{}
		s.db.Where("query_id = ? AND ebay_id = ?", qID, s1.ID).First(&q)
		if q.EbayID == "" {
			newAds = append(newAds, s1)
		}
	}

	return newAds
}
