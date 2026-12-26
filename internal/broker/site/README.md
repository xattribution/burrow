# Site: the public pages and the Connect server's own pages

`site.go` is a small package. It embeds everything here, holds the data types, renders the
templates, serves the static files and builds the Content-Security-Policy. The Connect server needs
only this:

```go
import "…/internal/broker/site"

site.Render(w, http.StatusOK, "signin.html", site.SignIn{Site: cfg, DeviceKind: "windows", Providers: …})
mux.Handle("GET /site/", site.Static())
mux.HandleFunc("GET /llms.txt", func(w http.ResponseWriter, r *http.Request) { site.RenderLLMs(w, cfg) })
```

`Render` sets the content type, the security headers and `Cache-Control: no-store` (landing, link and
legal pages: 5 minutes). If the data doesn't fit the template it writes nothing but a 500 and
returns the error. Don't parse the templates yourself: they use functions from `site.go`.

## Pages

Every type embeds `site.Site`, so `{{.Name}}` works everywhere. The product's name appears nowhere
in the templates as text. It comes from `Site.Name`.

| Route | Template | Data |
|---|---|---|
| `GET /` | `landing.html` | `Site` |
| `GET /signin`, `GET /account` when signed out | `signin.html` | `SignIn{Site, DeviceKind, Providers []Provider{ID, URL}, Password, Setup, Others, CSRF, Username, Error}` |
| `GET /setup` | `setup.html` | `Setup{Site, DeviceKind, First, CSRF, Action, Key, Username, Error, Field}` |
| `GET /reset` | `reset.html` | `Reset{Site, CSRF, Key, Username, Error}` |
| after the provider, before a device is bound | `consent.html` | `Consent{Site, DeviceKind, Email, CSRF, Action, Again, Cancel}` |
| `GET /device` | `device.html` | `Device{Site, CSRF, Action, Code, Error}` |
| `GET /l` | `link.html` | `Site` (uses `LinksDomain`) |
| `GET /account` | `account.html` | `Account{Site, Email, Provider, Plan, Relay, Devices, CSRF, …}` |
| errors and done states | `message.html` | `Message{Site, Title, Body, Action *Link}` |
| `GET /privacy`, `/terms`, `/security` | `privacy.html`, `terms.html`, `security.html` | `Site` |
| `GET /llms.txt` | `llms.txt.tmpl` (plain text) | `Site`, through `RenderLLMs` |

What the pages send back:

| Page | Request |
|---|---|
| signin | plain links (`GET Provider.URL`), not forms, because the next stop is another site. With `Password`: `POST Password` with `csrf`, `username`, `password` |
| setup | `POST Action` with `csrf`, `key`, `username`, `password` |
| reset | `POST /reset` with `csrf`, `key`, then the same again with `password` |
| consent | `POST Action` with `csrf`. **Cancel** is a link to `Cancel`. With `Again` (a server inside Burrow): a link to sign in as someone else |
| device | `POST Action` with `csrf`, `user_code` (as typed: ignore case, spaces and dashes) |
| link | `GET /l/status?host=<host>` → `{"online":bool,"last_seen":unix seconds or 0,"kind":"windows"}`. Any other status than 200 reads as "couldn't check". 404 reads as "this link's device isn't known here" |
| account | `POST /account/checkout` `csrf`, `period=month\|year`; `POST /account/portal` `csrf`; `POST /account/signout` `csrf`; `POST /account/delete` `csrf`, `confirm` (the account's email, or the username of someone who signs in with one, compare without case); `POST /account/password` `csrf`, `current`, `password`; `POST /account/login` `csrf`, `username`, `password` |

Things that are easy to get wrong:

- **The pages make promises the server has to keep.** Ask Google and Apple for the email address only
  (`openid email`). Set cookies only for signing in. Deleting an account cancels its Stripe
  subscription and frees its share hostnames. A new account's trial starts without a card. Direct connections between
  devices must not use relays or discovery servers of anyone else: the privacy page names no such party.
- **`Consent.Cancel`, `Link.URL` are `template.URL`**, because they can be `netspline://signin?…`, which
  html/template would otherwise blank out. Pass only URLs the server built or checked.
- **Forms that redirect elsewhere.** Browsers apply `form-action` to the redirect after a POST too.
  `Render` therefore allows `http://127.0.0.1:*`, `netspline:` and `burrow:` (the Burrow edition of the phone app) on the consent page, and
  Stripe on the account page. If billing goes elsewhere, change `csp` in `site.go`.
- **`Email` may be empty**, because Apple can leave it out. The pages say something else instead, and the
  delete form has no confirmation field then.
- **`Account.Recent`** says the person signed in within 10 minutes. If false, the page offers
  `ReauthURL` in place of the delete form. The server must check it again on the POST.
- **Apple's private relay address** is long. The pages wrap it.
- **Keys come after a `#`** in the links to `/setup` and `/reset`. `site.js` moves them into the field and
  off the address. Without scripts the person types the key.
- **Password fields have no `maxlength`**, because it would cut a pasted password without a word. The server
  says when one is too long.
- `/account#delete` is the public address for account deletion that Google Play asks for. It must
  work without the app, which it does: signing in on the web is enough.

## Config, and what the owner has to decide

`site.Default()` returns the values below. Everything public that can change is in it, once.

| Field | Default | Status |
|---|---|---|
| `Name` | `Netspline`, from `internal/product` | may change, see `docs/DESIGN.md`, section 19. `BURROW_CONNECT_NAME` sets another one for a server |
| `Price` | $4.99 a month, $39 a year, 30-day trial | **proposed**, not decided. The amounts shown must match Stripe |
| `Price.RelayGB`, `RelaySlowMbit` | 0, 0: nothing is said about a limit | fill these from the limits the server really enforces |
| `Downloads` | every platform, none available | set `Version` and `URL` when a build is published. An entry without a URL reads "Not available yet" |
| `Operator`, `Contact`, `LegalDate` | empty | needed before the hosted service opens. `Site.Missing()` lists what's absent, so the server can say so at start |
| `Image` | `ghcr.io/xattribution/netspline:latest` | the container image named in `llms.txt` |
| `SourceURL` | empty: no source links | |
| `Passwords`, `OnlyPasswords` | false | set by the server: people sign in with a username and password, and in no other way. The privacy and security pages follow |
| `SelfHosted` | false | true: no price, no sales copy, legal pages say the server's owner is responsible |

The privacy and terms pages describe what `docs/CONNECT.md` says the service does. They are not legal
advice and **a lawyer has to read them before money changes hands**. Refunds, governing law and
retention periods are left out because nobody has decided them.

## Files

`tokens.css` is an identical copy of `web/app/tokens.css`; a test compares them. The typeface and the components
come from `internal/look`, which `Static` puts in front of `site.css`; that file has only what the site adds. `link.js` runs the `/l` page; `site.js` picks the visitor's platform for the
download button and formats times in the visitor's time zone. Every page except `/l` works without
scripts, and `/l` says why it can't.

Run the tests with `go test ./internal/broker/site`.
