package telegram

import (
	"errors"
	"fmt"
	"html"
	"os"
	"strconv"
	"strings"

	"github.com/rs/zerolog/log"

	"github.com/danielstefank/kleinanzeigen-alert/pkg/model"
	"github.com/danielstefank/kleinanzeigen-alert/pkg/scraper"

	"github.com/danielstefank/kleinanzeigen-alert/pkg/storage"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api"
)

// Bot will store the token the internal telegram bto and the storage
type Bot struct {
	token       string
	internalBot *tgbotapi.BotAPI
	storage     *storage.Storage
}

// CreateBot will create a new bot with the given token and storage
func CreateBot(token string, storage *storage.Storage) *Bot {
	bot := new(Bot)
	bot.token = token
	bot.storage = storage
	return bot
}

// Init will create the internal bot
func (b *Bot) Init() {
	bot, err := tgbotapi.NewBotAPI(b.token)

	b.internalBot = bot

	if err != nil {
		log.Panic().Err(err).Msg("could not initialize bot")
		os.Exit(1)
	}
}

// Start starts the bot and listens for commands this will not return
func (b *Bot) Start() {
	lastUpdateID := -1

	for {
		u := tgbotapi.NewUpdate(lastUpdateID + 1)
		u.Timeout = 60

		updates, err := b.internalBot.GetUpdatesChan(u)

		if err != nil {
			log.Error().Err(err).Msg("could not get latetst message updates for telegram bot")
			continue
		}

		for update := range updates {

			if update.Message == nil { // ignore any non-Message updates
				continue
			}

			log.Debug().
				Str("telegram_msg", update.Message.Text).
				Str("telegram_username", update.Message.Chat.UserName).
				Msg("Got new message")

			switch update.Message.Command() {
			case "start":
				log.Debug().Str("telegram_username", update.Message.Chat.UserName).Msg("Starting bot.")
				b.sendMsgRaw(generateHelpText(), update.Message.Chat.ID)
			case "help":
				b.sendMsgRaw(generateHelpText(), update.Message.Chat.ID)
			case "list":
				go func() {
					queries := b.storage.ListForChatID(update.Message.Chat.ID)
					b.sendQueries(update.Message.Chat.ID, queries)
				}()
			case "add":
				go func() {
					msg := "success"
					q, err := getQueryFromArgs(update.Message.CommandArguments(), update.Message.Chat.ID, b.storage.AddNewQuery)

					if err != nil {
						msg = "Um eine Suche hinzuzufügen schreibe <code>/add {Suchbegriff}, {Stadt/PLZ}, {Radius}, {Max Preis ohne \"€\", \",\",\".\"}, {Min Preis ohne \"€\", \",\",\".\"}?</code>"
					} else {
						msg = fmt.Sprintf("Suche für <b>%s</b> in <b>%s</b> hinzugefügt. ID: <b>%d</b>", q.Term, q.CityName, q.ID)
						log.Info().
							Str("telegram_username", update.Message.Chat.UserName).
							Str("term", q.Term).
							Str("city", q.CityName).
							Int("radius", q.Radius).
							Msg("added new query.")
					}

					b.sendMsgRaw(msg, update.Message.Chat.ID)
				}()
			case "ebay":
				go func() {
					msg := "success"
					chatID := update.Message.Chat.ID
					q, err := getQueryFromArgs(update.Message.CommandArguments(), chatID, b.storage.AddNewEbayQuery)

					if errors.Is(err, scraper.ErrEbayNotConfigured) {
						msg = "eBay ist für diesen Bot nicht eingerichtet (EBAY_CLIENT_ID / EBAY_CLIENT_SECRET fehlen)."
					} else if err != nil && !errors.Is(err, errInvalidArgs) && !errors.Is(err, storage.ErrInvalidLocation) {
						msg = "eBay-Anzeigen konnten nicht geladen werden, versuche es später noch einmal."
					} else if err != nil {
						msg = "Um eine eBay-Suche hinzuzufügen schreibe <code>/ebay {Suchbegriff}, {PLZ oder Deutschland}, {Radius}, {Max Preis ohne \"€\", \",\",\".\"}?, {Min Preis ohne \"€\", \",\",\".\"}?</code>"
					} else {
						msg = fmt.Sprintf("eBay-Suche für <b>%s</b> in <b>%s</b> hinzugefügt. ID: <b>%d</b>", html.EscapeString(q.Term), q.CityName, q.ID)
						if q.CityName != "Deutschland" && q.Radius > 0 {
							msg += "\nHinweis: Mit PLZ und Radius findet eBay nur Artikel, die abgeholt werden können."
						}
						log.Info().
							Str("telegram_username", update.Message.Chat.UserName).
							Str("term", q.Term).
							Str("city", q.CityName).
							Int("radius", q.Radius).
							Msg("added new ebay query.")
					}

					b.sendMsgRaw(msg, chatID)
				}()
			case "link":
				go func() {
					msg := "success"
					q, err := b.storage.AddNewQueryViaLink(update.Message.CommandArguments(), update.Message.Chat.ID)

					if errors.Is(err, scraper.ErrEbayNotConfigured) {
						msg = "eBay ist für diesen Bot nicht eingerichtet (EBAY_CLIENT_ID / EBAY_CLIENT_SECRET fehlen)."
					} else if err != nil {
						msg = "Um eine Suche via Link hinzuzufügen nutze <code>/link {link}</code> mit einem validen Kleinanzeigen- oder eBay-Suchlink"
					} else {
						msg = fmt.Sprintf("%s-Linksuche für <b>%s</b> hinzugefügt. ID: <b>%d</b>", platformName(*q), html.EscapeString(*q.CustomLink), q.ID)
						log.Info().
							Str("telegram_username", update.Message.Chat.UserName).
							Str("link", *q.CustomLink).
							Msg("added new query.")
					}

					b.sendMsgRaw(msg, update.Message.Chat.ID)
				}()
			case "remove":
				go func() {
					msg := "success"
					args := update.Message.CommandArguments()

					if len(args) == 0 {
						msg = "Um zu entfernen schreibe <code>/remove {ID}</code>. Die ID bekommst du vom <code>/list</code> Befehl."
					} else {
						id, err := strconv.ParseUint(strings.Trim(args, " "), 10, 0)

						if err != nil {
							msg = "Konnte ID nicht lesen. Diese sollte eine ganze positive Zahl sein."
						} else {
							removedQ := b.storage.RemoveByID(uint(id), update.Message.Chat.ID)
							if removedQ == nil {
								msg = "Suche nicht gefunden."
							} else {
								term := removedQ.Term

								if removedQ.CustomLink != nil {
									term = "Link"
								}

								msg = fmt.Sprintf("Suche für %s entfernt", term)
								log.Debug().
									Str("telegram_username", update.Message.Chat.UserName).
									Str("term", removedQ.Term).
									Str("city", removedQ.CityName).
									Int("radius", removedQ.Radius).
									Msg("query removed")
							}
						}

					}

					b.sendMsgRaw(msg, update.Message.Chat.ID)
				}()
			case "clear":
				go func() {
					b.sendMsgRaw("kommt bald.", update.Message.Chat.ID)
				}()
			default:
				b.sendMsgRaw("Das Kommando kenne ich nicht.", update.Message.Chat.ID)
			}

			lastUpdateID = update.UpdateID
		}
	}
}

// SendAds send the given ad the the given chatId
func (b *Bot) SendAds(chatID int64, ads []scraper.Ad, q model.Query) error {
	for _, ad := range ads {
		term := q.Term

		if q.CustomLink != nil {
			term = "Link"
		}
		term = platformName(q) + ": " + term

		var err error
		if ad.ImageURL != "" {
			err = b.sendPhoto(chatID, ad.ImageURL, formatAd(ad, term, int(q.ID)), formatAdRaw(ad, term, int(q.ID)))
		} else {
			err = b.sendMsg(formatAd(ad, term, int(q.ID)), formatAdRaw(ad, term, int(q.ID)), chatID)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (b *Bot) SendMsg(chatID int64, msg string) error {
	return b.sendMsg(msg, msg, chatID)
}

// sendPhoto sends a picture by URL with the message as caption. If Telegram
// cannot load the picture, the message is sent as text instead.
func (b *Bot) sendPhoto(chatID int64, photoURL string, caption string, raw string) error {
	photo := tgbotapi.NewPhotoShare(chatID, photoURL)
	photo.Caption = caption
	photo.ParseMode = tgbotapi.ModeHTML

	if _, err := b.internalBot.Send(photo); err != nil {
		log.Debug().Err(err).Str("photo", photoURL).Msg("could not send photo, sending text instead")
		return b.sendMsg(caption, raw, chatID)
	}
	return nil
}

func (b *Bot) sendQueries(chatID int64, queries []model.Query) {
	if len(queries) == 0 {
		b.sendMsg(
			"Keine Suchen gefunden. Füge ein mit <code>/add</code> hinzu.",
			"Keine Suchen gefunden. Füge ein mit /add hinzu.",
			chatID)
	} else {
		for _, q := range queries {
			b.sendMsg(formatQuery(q), formatQueryRaw(q), chatID)
		}
	}
}

func (b *Bot) sendMsgRaw(msg string, chatID int64) error {
	return b.sendMsg(msg, msg, chatID)
}

func (b *Bot) sendMsg(msg string, raw string, chatID int64) error {
	telegramMessage := tgbotapi.NewMessage(chatID, msg)
	telegramMessage.ParseMode = tgbotapi.ModeHTML

	_, err := b.internalBot.Send(telegramMessage)

	if err != nil {
		if err.Error() == blocked {
			log.Info().Msg("the bot was blocked by the user. could not send message.")
			return errors.New("user blocked the bot")
		}

		if err.Error() == deactivated {
			log.Info().Msg("the bot was deactivated. could not send message.")
			return errors.New("user is deactivated")
		}

		if strings.HasPrefix(err.Error(), "Bad Request: can't parse entities") {
			log.Info().Str("msg", telegramMessage.Text).Msg("msg has invalid html. trying to send raw data.")
			telegramMessage := tgbotapi.NewMessage(chatID, raw)

			_, err := b.internalBot.Send(telegramMessage)

			if err != nil {
				log.Warn().Err(err).Str("send_message", msg).Msg("could not send telegram message")
			}
			return nil
		}

		log.Warn().Err(err).Int64("chat_id", chatID).Msg("could not send telegram message")
	}

	return nil
}

func formatQuery(q model.Query) string {
	var b strings.Builder
	f := fmt.Sprintf
	b.WriteString(f("Plattform: <b>%s</b>\n", platformName(q)))
	if q.CustomLink != nil {
		b.WriteString(f("Link: %s\n", html.EscapeString(*q.CustomLink)))
		b.WriteString(f("ID: <b>%v</b>", q.ID))
	} else {
		b.WriteString(f("Suchbegriff: <b>%s</b>\n", q.Term))
		b.WriteString(f("Radius: <b>%v km</b>\n", q.Radius))
		b.WriteString(f("Stadt: <b>%s</b>\n", q.CityName))
		b.WriteString(f("ID: <b>%v</b>", q.ID))

		if q.MaxPrice != nil {
			b.WriteString(f("\nMax Preis: <b>%v €</b>", *q.MaxPrice))
		}

		if q.MinPrice != nil {
			b.WriteString(f("\nMin Preis: <b>%v €</b>", *q.MinPrice))
		}
	}

	return b.String()
}

func formatQueryRaw(q model.Query) string {
	var b strings.Builder
	f := fmt.Sprintf
	b.WriteString(f("Plattform: %s\n", platformName(q)))

	if q.CustomLink != nil {
		b.WriteString(f("Link: %s\n", *q.CustomLink))
		b.WriteString(f("ID: %v", q.ID))
	} else {
		b.WriteString(f("Suchbegriff: %s\n", q.Term))
		b.WriteString(f("Radius: %v km\n", q.Radius))
		b.WriteString(f("Stadt: %s\n", q.CityName))

		if q.MaxPrice != nil {
			b.WriteString(f("Max Preis: %v €", q.MaxPrice))
		}

		if q.MinPrice != nil {
			b.WriteString(f("Max Preis: %v €", q.MinPrice))
		}
	}

	return b.String()
}

func formatAd(ad scraper.Ad, term string, id int) string {
	var b strings.Builder
	f := fmt.Sprintf
	b.WriteString(f("<b>%s</b> - %s\n", ad.Title, ad.Price))
	b.WriteString(f("in %s\n", ad.Location))
	b.WriteString(f("For search \"%s\" (ID: %v)\n", term, id))
	b.WriteString(f("<a href=\"%s\">Hier klicken!</a>", ad.Link))

	return b.String()
}

func formatAdRaw(ad scraper.Ad, term string, id int) string {
	var b strings.Builder
	f := fmt.Sprintf
	b.WriteString(f("%s - %s\n", ad.Title, ad.Price))
	b.WriteString(f("in %s \n", ad.Location))
	b.WriteString(f("For search \"%s\" (ID: %v)\n", term, id))
	b.WriteString(f("Link: %s", ad.Link))

	return b.String()
}

// addQueryFunc creates a query, e.g. storage.AddNewQuery or storage.AddNewEbayQuery
type addQueryFunc func(term string, city string, radius int, price *int, minPrice *int, chatID int64) (*model.Query, error)

func platformName(q model.Query) string {
	if q.IsEbay() {
		return "eBay"
	}
	return "Kleinanzeigen"
}

// errInvalidArgs means the command arguments could not be parsed
var errInvalidArgs = errors.New("invalid arguments")

func getQueryFromArgs(args string, chatID int64, add addQueryFunc) (*model.Query, error) {
	arr := strings.SplitN(args, ",", -1)

	if len(arr) < 3 || len(arr) > 5 {
		return nil, errInvalidArgs
	}

	term := arr[0]
	city := arr[1]

	radius, err := strconv.Atoi(strings.Trim(arr[2], " "))
	if err != nil {
		return nil, errInvalidArgs
	}

	var q *model.Query

	if len(arr) > 3 {
		price, err := strconv.Atoi(strings.Trim(arr[3], " "))

		if err != nil {
			return nil, errInvalidArgs
		}

		if len(arr) > 4 {
			minPrice, err := strconv.Atoi(strings.Trim(arr[4], " "))

			if err != nil {
				return nil, errInvalidArgs
			}

			q, err = add(term, city, radius, &price, &minPrice, chatID)
		} else {
			q, err = add(term, city, radius, &price, nil, chatID)
		}

	} else {
		q, err = add(term, city, radius, nil, nil, chatID)
	}

	if err != nil {
		log.Warn().Err(err).
			Str("term", term).
			Str("city", city).
			Int("radius", radius).
			Msg("could not create query")

		return nil, err
	}

	return q, nil
}

func generateHelpText() string {
	var b strings.Builder
	f := fmt.Sprintf
	b.WriteString(f("<u>Hinzufügen von Suchen</u>\n"))
	b.WriteString(f("schreibe <code>/add {Suchbegriff}, {Stadt/PLZ}, {Radius}, {Max Preis ohne \"€\", \",\",\".\"}?, {Min Preis ohne \"€\", \",\",\".\"}?</code>\n"))
	b.WriteString(f("z.B. <code>/add Fahrrad, Köln, 20</code>\n"))
	b.WriteString(f("Dies führt jede minute eine Suche aus und du kommst die neuesten Einträge hier.\n"))

	b.WriteString(f("\n"))
	b.WriteString(f("<u>eBay-Suchen hinzufügen</u>\n"))
	b.WriteString(f("schreibe <code>/ebay {Suchbegriff}, {PLZ oder Deutschland}, {Radius}, {Max Preis}?, {Min Preis}?</code>\n"))
	b.WriteString(f("z.B. <code>/ebay Fahrrad, 50667, 20</code>\n"))

	b.WriteString(f("\n"))
	b.WriteString(f("<u>Suche per Link</u>\n"))
	b.WriteString(f("schreibe <code>/link {Link}</code> mit einem Kleinanzeigen- oder eBay-Suchlink\n"))

	b.WriteString(f("\n"))
	b.WriteString(f("<u>Listen von alles Suchen</u>\n"))
	b.WriteString(f("schreibe <code>/list</code>\n"))
	b.WriteString(f("Dies listet alle deine aktuellen Suchen\n"))

	b.WriteString(f("\n"))
	b.WriteString(f("<u>Entfernen von Suchen</u>\n"))
	b.WriteString(f("schreibe <code>/remove {ID}</code>\n"))
	b.WriteString(f("Die ID erhältst du aus dem List Befehl. Dies Löscht die Suche und du erhältst für sie keine Nachrichten mehr.\n"))

	return b.String()
}
