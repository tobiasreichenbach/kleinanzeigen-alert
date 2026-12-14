# Kleinanzeigen-alert


Telegram bot that notifies you of new Kleinanzeigen listings.
Run it yourself with the instructions below.


## Installation
Get your telegram token from [@botfarther](https://t.me/botfarther)

Run with docker-compose:

```bash
    git clone https://github.com/DanielStefanK/kleinanzeigen-alert.git alert && cd alert
    nano docker-compose.yaml //replace mytoken with your obtained token
    docker-compose up
```
eBay search pages are loaded in a headless Chrome ([browserless](https://github.com/browserless/browserless), started by docker-compose) because eBay often blocks plain HTTP requests.
Change `myBrowserToken` in `docker-compose.yaml` (it appears twice). Without `BROWSER_WS_URL` eBay is fetched with plain HTTP.
Note: browserless is licensed under SSPL, which is free for non-commercial use.

with go on your system (Go 1.25+):

```bash
    git clone https://github.com/DanielStefanK/kleinanzeigen-alert.git alert && cd alert
    export TELEGRAM_APITOKEN=mytoken //replace mytoken with your obtained token
    go get
    go run main.go
```

## Usage/Examples

### Add search
write `/add {search term}, {city/zip}, {radius}, {optional max price without "€" and no decimal}?, {optional min price without "€" and no decimal}?`
e.g. `/add bicycle, Cologne, 20`
This will perform a search every minute and you will get the latest entries here.

To search all of Germany use `Deutschland` as city, e.g. `/add bicycle, Deutschland, 0`

### Add eBay search
write `/ebay {search term}, {zip code or Deutschland}, {radius}, {optional max price}?, {optional min price}?`
e.g. `/ebay bicycle, 50667, 20`
Searches ebay.de (newest listings first). eBay only accepts postal codes as location, not city names.

### Search lists of everything
write `/list`
This will list all your current searches

### Remove searches
write `/remove {ID}`
You get the ID from the list command. This will delete the search and you will no longer receive messages for it.



### Add Custom Link
write `/link {Link}`
You can also provide a custom link for the bot to scrape. This link is validated to be something like `https://www.kleinanzeigen.de/s-XXXX` or an eBay search link like `https://www.ebay.de/sch/i.html?_nkw=XXXX` (eBay links are always sorted by newest listings).


## Author
- [@DanielStefanK](https://github.com/DanielStefanK)