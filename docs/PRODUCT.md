# Product brief: the consumer edition

December 2026. Facts come from the market research of 2026-12-24. **[S]** was only read in a search extract, **[U]** is unverified or from memory, **[J]** is our judgment. Reopen the sources before quoting a number in public.

## Who it is for

Someone with two to five devices and files on more than one of them, who pays for cloud storage and resents it: it moved their folders, filled up, or could lock them out. They don't know what a NAS is and don't need one. Second: people who already own a NAS or always-on PC and want the rest of the family to reach it without setting up a server.

Not for: teams, people whose only computer is a laptop that is usually closed, or anyone looking for a backup.

## The promise

**Your files stay on your devices. We connect them. You pay for that, so you aren't the product.**

What holds it up: files aren't stored with us, relayed data is sealed with keys we don't have, and only a device you own can add another. What we say as plainly: it isn't a backup, a device must be on, we see email, device count and kind, IP addresses, online times, amount relayed and billing, and share links have one limit in theory (`docs/CONNECT.md`, section 1).

## Alternatives, and why someone would pick this

| Alternative | What it does well | Why switch |
|---|---|---|
| OneDrive, iCloud, Google Drive, Dropbox | Files available when every device is off; part of the system | Files stay yours and in place; no storage bill that grows. Dropbox Plus is $9.99 a month billed yearly [S] |
| **NOKL**, the nearest | One account, drives of your other devices, on six platforms, core said to be free [S] | Not proven yet. Scoped AI access, links from the device and self-hosting are candidates [J]. **Nobody here has tried NOKL** |
| Tailscale with Taildrive | Strong transport; personal use free [S] | No policy files. Taildrive is still alpha, and phones can't share [S] |
| Synology QuickConnect | Free with the hardware | No Synology needed; shows when a connection is relayed |
| Syncthing, Resilio | No server, mature | Browse without copying everything everywhere |
| LocalSend, Blip | Free and quick for sending one file | A drive you can browse, also away from home |

"Device-to-device drive" alone isn't a difference. The wager is the combination: a real drive, links that need no upload, AI limited to chosen folders, and setup that a relative can finish. We found no product with all four, but didn't search exhaustively.

## Price (proposed)

One plan, **$4.99 a month or $39 a year** per household, 30 days free without a card. Self-hosting the Connect server is free.

- It sits between Plex Remote Watch Pass ($2.99) and Home Assistant Cloud ($6.50), and well under 2 TB of cloud storage [S].
- Free rivals set the ceiling. The fee buys support, reliability and no ads.
- The main cost is relayed traffic, about €0.10 for 100 GB at a low-cost host and $2 at an expensive one [S]. **Share links are always relayed**, so they dominate it. Proposed limit: 100 GB a month, then 5 Mbit/s rather than a cutoff. Publish it; never say "unlimited".
- No lifetime plan: the relay is an ongoing cost.
- If someone stops paying, the home network keeps working. Never charge later for something launched as free.

**Gap:** a household is one account today, so everyone on it sees the same shared folders. The site says so. Separate people with separate folders is the most likely first request.

## Name and trademark

The owner's choice, for now: the consumer edition is **Netspline**. The self-hosted open-source project stays **Burrow**. The owner likes Burrow and may still change this, so it is built to be easy to change until the first store upload.

| Address | For | State |
|---|---|---|
| `netspline.com` | the website | owned by the owner, not set up |
| `connect.netspline.com` | the Connect server | not set up. Desktop builds have no default server until it runs; the Android app already names this one, so signing in there works only with `BURROW_CONNECT_URL` set at build time until then |
| `<random>.eezg.net` | share links, on a domain of their own | owned by the owner, not set up |

Why not Burrow for the paid product:

- US registration 6082004, BURROW, class 42, software as a service [S]. Its maintenance grace period may have ended around 2026-12-16 [U], so check USPTO TSDR. Unregistered rights could survive a cancellation.
- "Burrow for Mac" is a file manager on sale now [S]: the closest risk of confusion.
- burrow.com belongs to the furniture company [S]. The status of burrow.dev is unknown.

**Netspline hasn't been searched as a trademark.** Have a lawyer do that before the first store upload. Against it: it is longer, harder to say, and tells a newcomer less than Burrow does [J].

### Changing the name

One name in each codebase:

| Where | What |
|---|---|
| `internal/product/product.go` | `Name` and `ID` (the link address and the names of files) |
| `web/app/index.html` | `<title>` |
| `desktop/main.go` | `appName`, `appID`, `scheme`. The packages, installers and the `connect` workflow read these |
| `android/app/build.gradle.kts` | the `netspline` line of `editions` (application ID, name, link scheme) and the default server above it; the flavor's own name also appears in `release.yml`, `android/ci/device-tests.sh` and the tests |
| `desktop/build/icons.mjs` | the icon: shape and colors. Running it redraws every file, for all apps and the site |

`go test ./internal/product` fails when the first three don't agree. A server can be given another name without a build, with `BURROW_CONNECT_NAME`.

Also by hand: the tests that expect `Netspline` on screen (`web/app/test/_test.mjs`) or `netspline://` (`internal/broker`), the comment at the top of `internal/drive/drive.go`, this file, `docs/CONNECT.md`, the README and `deploy/connect/`.

IDs that can't change after the first release without people losing something:

| ID | Value |
|---|---|
| Links that open the app | `netspline://`. The server also accepts `burrow://signin`, for the Burrow build of the phone app |
| Mac bundle, Windows and Linux app | `com.netspline.desktop` |
| Android | `com.netspline.app` |
| Settings and keys on a computer | the `Netspline` folder in `%LocalAppData%`, `~/Library/Application Support` or `~/.config` |
| The drive | the `Netspline` folder in the home folder |

What stays `burrow` whatever the product is called: the Go module and command, `BURROW_…` variables, header names, labels inside keys, signatures and the tunnel (`burrow-account-v1`, `burrow-tunnel/1`), `.burrow-` files, `burrow-connect`, `burrow-tether`, the container image and the self-hosted web pages. Changing those would stop old and new devices from understanding each other, or rename the open-source project. A NAS that joined an account runs the Burrow image.

## Store rules that shape the build

- **Android files.** The whole core flow must work with the folder picker and media permissions. All-files access needs a declaration and can be refused, as Nextcloud found in 2024 [S]. Submit it later, on its own.
- **Payment.** Launch with Play Billing, and In-App Purchase on iPhone. The server should accept a plan bought in any of the three places. Links from the app to web checkout vary by country and are changing, so put them behind a remote switch.
- **Sign-in.** Google alone isn't enough on iPhone; Apple's rule 4.8 needs an equivalent private option. Sign in with Apple meets it. Never join accounts by matching email.
- **Account deletion.** Must be possible in the app and on a public web page. The web address is `/account#delete`.

## The first ten minutes

1. **Install** with no security warning. Signed on Windows and Mac, and it explains the firewall question before the system asks.
2. **Choose folders.** Nothing is chosen in advance. "Files stay where they are."
3. **Second device, at once.** With one device the product looks empty, so show the QR code right away.
4. **First file from away.** A real photo opens on the phone, off home Wi-Fi, in seconds. This is the moment that tells us it worked. Measure it only in user tests, since the product has no analytics.
5. **First sleeping device.** "Office PC is asleep. Last seen 2:14 PM." Never a spinner or an empty folder.

## Out of scope for the first release

Backup or versioned copies in our cloud, team features, editing together, an iPhone app (needs its own build and review), public hosting of large downloads, lifetime plans, and any reading of files by us, for abuse checks included.

## Decisions for the owner

| Decision | Recommendation | Needed before |
|---|---|---|
| Name | **Chosen for now: Netspline.** Lawyer's search before it is final | Store upload |
| Price and relay limit | As above | Stripe products, site |
| Refunds, governing law, retention periods | None written yet. A lawyer reads terms and privacy | Charging anyone |
| Who runs it: legal entity and contact address | None set; the server lists what's missing | Opening the site |
| Domains | **Chosen:** `netspline.com`, with the server on `connect.netspline.com`, and `eezg.net` for links, so an abuse report can't take down both. Nothing is set up yet: DNS, server, then the default server of the builds | Launch |
| Let's Encrypt limit | 50 new certificates per domain per week. Ask for more early | More than 50 new sharing devices a week |
| Abuse of links | Report address, a switch per link address, and possibly links for paying accounts only | Launch |
| Code signing (Windows, Apple) | Buy both | First public download |
| NOKL | Install it and use it for a week | Settling the pitch |
