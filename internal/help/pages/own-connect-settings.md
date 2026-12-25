---
title: Every setting of the Connect server
about: The environment variables of your own Connect server, what each one does, and what happens if you leave it out.
for: connect
words: environment variables, env file, configuration, config, stripe, relay limit, iroh relays, certificate, tls, port, health check, backup command, cloudflare tunnel
related: own-connect, own-logins, trouble-server
---

They go into the file `.env` next to `compose.yaml`. Leave a line empty to use the default. `docker compose run --rm connect check` lists every mistake at once.

## Needed

| Setting | What it does |
|---|---|
| `BURROW_CONNECT_URL` | The address people and devices use, such as `https://connect.example.com`. No port, no path |

That's all for a server with usernames and passwords.

## Signing in

| Setting | What it does |
|---|---|
| `BURROW_CONNECT_PASSWORDS` | [Usernames and passwords](own-logins). Empty turns them on if neither Google nor Apple is set up. `1` keeps them on next to those, `0` turns them off |
| `BURROW_CONNECT_GOOGLE_CLIENT_ID`, `BURROW_CONNECT_GOOGLE_CLIENT_SECRET` | Sign-in with Google. Set both or neither |
| `BURROW_CONNECT_APPLE_SERVICES_ID`, `BURROW_CONNECT_APPLE_TEAM_ID`, `BURROW_CONNECT_APPLE_KEY_ID`, `BURROW_CONNECT_APPLE_KEY_FILE` | Sign-in with Apple. Set all four or none. The last one is the path to the `.p8` file, `/run/secrets/apple.p8` |

At least one way to sign in is needed. A server with payments needs Google or Apple, and doesn't take passwords.

## Links for other people

| Setting | What it does |
|---|---|
| `BURROW_CONNECT_LINKS_DOMAIN` | Each device gets a random name under this domain for its links. It has to be another domain than the server's. Empty turns links off |

## Certificate and ports

| Setting | What it does |
|---|---|
| `BURROW_CONNECT_ACME_EMAIL` | Where Let's Encrypt may write about your certificate. The certificate itself comes and renews by itself |
| `BURROW_CONNECT_ACME_DIRECTORY` | Another certificate service. For trying things out, use Let's Encrypt's staging address |
| `BURROW_CONNECT_TLS_CERT`, `BURROW_CONNECT_TLS_KEY` | Your own certificate files. They're read again when they change |
| `BURROW_CONNECT_ADDR` | The port for HTTPS inside the container. The default is `:47833` |
| `BURROW_CONNECT_HTTP_ADDR` | Plain HTTP for a reverse proxy, such as `:47834`. Turns HTTPS off, unless `BURROW_CONNECT_ADDR` is set too |
| `BURROW_CONNECT_TRUSTED_PROXIES` | The proxy's addresses or networks, separated by commas. Only from these the visitor's address is believed |
| `BURROW_CONNECT_HEALTH_ADDR` | Where the health check asks. The default is `127.0.0.1:47835`. Change it for a second server on one machine |

## How much and how fast

| Setting | What it does |
|---|---|
| `BURROW_CONNECT_RELAY_GB` | Gigabytes an account may send through the server each month at full speed. 0 is no limit. The default is 0, or 100 with Stripe |
| `BURROW_CONNECT_RELAY_SLOW_MBIT` | The speed after that, for all devices of the account together. The default is 5 |
| `BURROW_CONNECT_RELAYS` | Addresses of iroh relays, separated by commas. They help two devices on different networks find a direct way. Without any, devices use the same network or this server |
| `BURROW_CONNECT_STUN_ADDR` | The UDP address where the server tells a device how it looks from outside, `:3478` by default. Publish that port to let files that are [sent with a code](transfers) go straight from one computer to the other |
| `BURROW_CONNECT_STUN` | Other servers that do this, as `host:port`, separated by commas |
| `BURROW_CONNECT_PROGRAMS` | The folder with the sending programs that the page behind a code offers. The container image brings its own |

## Data

| Setting | What it does |
|---|---|
| `BURROW_CONNECT_DATA` | The folder for the database and the certificates. The default is `/data` |

## Payments

Only if you charge for the service. Without them every account is free.

| Setting | What it does |
|---|---|
| `BURROW_CONNECT_STRIPE_KEY` | A restricted key with write access to customers, checkout sessions, subscriptions and the customer portal |
| `BURROW_CONNECT_STRIPE_WEBHOOK_SECRET` | The signing secret of the webhook at `/v1/stripe/webhook` |
| `BURROW_CONNECT_STRIPE_PRICE_MONTHLY`, `BURROW_CONNECT_STRIPE_PRICE_YEARLY` | The IDs of the two prices |
| `BURROW_CONNECT_STRIPE_TAX` | 1 lets Stripe add sales tax and VAT |
| `BURROW_CONNECT_PRICE_MONTHLY_TEXT`, `BURROW_CONNECT_PRICE_YEARLY_TEXT` | What the website says. It has to match the prices in Stripe |

## The website

| Setting | What it does |
|---|---|
| `BURROW_CONNECT_NAME` | The name on every page, in these help pages too |
| `BURROW_CONNECT_OPERATOR` | Who runs the server, for the privacy page |
| `BURROW_CONNECT_CONTACT` | An email address for questions and complaints |
| `BURROW_CONNECT_LEGAL_DATE` | When the privacy and terms pages last changed, as in "January 5, 2027" |
| `BURROW_CONNECT_SOURCE_URL` | The link to the source code |
| `BURROW_CONNECT_IMAGE` | The container image that the instructions for AI agents name |
| `BURROW_CONNECT_DOWNLOADS_FILE` | A JSON file with the downloads the website offers |

## For developers

`BURROW_CONNECT_DEV` set to 1 adds a sign-in without a password. The server then only runs at an address of this machine.

## Secrets from files

`BURROW_CONNECT_GOOGLE_CLIENT_SECRET`, `BURROW_CONNECT_STRIPE_KEY` and `BURROW_CONNECT_STRIPE_WEBHOOK_SECRET` can come from a file instead. Add `_FILE` to the name and give the path, as with Docker secrets.

## Commands

| Command | What it does |
|---|---|
| `burrow-connect` | Run the server |
| `burrow-connect check` | Check the settings, name the ways to sign in, and stop |
| `burrow-connect invite` | Print a link for [one more person](own-logins#invite-someone) to make a login |
| `burrow-connect reset-password <username>` | Print a link that [sets a new password](own-logins#set-a-new-password-for-someone) |
| `burrow-connect healthcheck` | Succeed if the server on this machine is up |
| `burrow-connect backup <file>` | Copy the database, also while the server runs. `-` writes it to the output |
| `burrow-connect restore <file>` | Put a backup in place. Stop the server first |
| `burrow-connect block-host <host>` | Turn one device's links off. `unblock-host` undoes it |
| `burrow-connect version` | Show the version |
