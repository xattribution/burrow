# Run your own Connect server

The Connect server, called Netspline Connect in the app, lets a person's devices find each other. It signs people in, with a username and password or with Google or Apple, stores each account's signed list of devices, carries encrypted traffic between devices that can't reach each other directly, and passes visitors of a share link through to the device that has the file.

It can't read any of that traffic, and it can't add a device to an account. [docs/CONNECT.md](../../docs/CONNECT.md) explains why.

It is one program and one SQLite file. A small VPS with 1 CPU and 512 MB of memory is a sensible start. Its internet connection matters most, because relayed files and share downloads pass through it twice: in and out.

## What you need

- A machine with Docker whose port **443** is reachable from the internet
- A domain name for the server, like `connect.example.com`
- For share links: a **second** domain, like `example-links.net`

Signing in needs nothing else: you make a username and password when you first open the server. [Google and Apple](#google) are optional.

## Quick start

```bash
git clone https://github.com/xattribution/netspline.git
cd burrow/deploy/connect
cp .env.example .env && chmod 600 .env && mkdir -p secrets
```

1. Add the [DNS records](#dns).
2. Set `BURROW_CONNECT_URL` in `.env`, and `BURROW_CONNECT_LINKS_DOMAIN` if you want share links.
3. Check the settings, then start:

   ```bash
   docker compose build
   docker compose run --rm connect check
   docker compose up -d
   docker compose logs
   ```
4. Open the link from the last line of the log. It leads to a page that asks for a username and password. That is your [login](#logins). The first visit takes a few seconds while the server gets its certificate.
5. On each device, open the app, choose **Use my own server** on its first screen and type your address. Then sign in. A container has no first screen: add it with a join code from **Devices > Add device**, which names your server, or set `BURROW_CONNECT_URL` to your address before starting it.

## On TrueNAS at home

For your own devices, a NAS you already run is enough. For other people, use a rented server: their sign-ins and traffic then don't depend on your home connection, or come through it.

[truenas-app.yaml](truenas-app.yaml) is the whole app, for a NAS behind a reverse proxy that you already have:

1. Change the address in it to the one you want, like `https://connect.example.com`.
2. **Apps → Discover Apps → ⋮ → Install via YAML**, name it `connect`, and paste the file.
3. Point that address at port **47834** of the NAS in your proxy, [as below](#certificates-and-share-links).
4. Open the app's **Logs** in TrueNAS and follow the link in the last line. It asks for a username and password. If the address doesn't open yet, fix the proxy first; the link stays the same until it's used.
5. On your devices, choose **Use my own server** and type the address.

Everything is in the volume `data`. TrueNAS keeps it when you update or stop the app. To have it in a dataset, so your snapshots cover it, make one that user 568 owns, add `user: "568:568"` under `restart`, and put its path in place of `data`: `- /mnt/pool/apps/connect:/data`.

`BURROW_CONNECT_TRUSTED_PROXIES` lists the private networks a proxy at home can be on, so that limits count visitors and not the proxy. If you make port 47834 reachable for people you don't trust, name only the proxy's address there.

**Without a proxy.** TrueNAS uses port 443 for itself, so the app can listen on 47833 instead and get its own certificate:

| Your router's port 443 | Do this | Links from other devices |
|---|---|---|
| goes to a reverse proxy | use the file as it is | don't work |
| is free | forward it to the NAS, port **47833**. In the file, publish `47833:47833`, and leave out `BURROW_CONNECT_HTTP_ADDR` and `BURROW_CONNECT_TRUSTED_PROXIES` | work |
| goes to a proxy that can pass TCP on by name | the same, and pass this server's name on to port 47833 | work |

If your devices can't open the address while they are at home, your router doesn't lead its own public address back in. Give the name the NAS's local address in your home DNS; this only works if port 443 answers there too, so it is easiest with the proxy.

- **Update:** pull the image in **System → Shell** (`sudo docker pull ghcr.io/xattribution/netspline:connect-preview`), then **Stop** and **Start** the app.
- **Your own image:** `sudo docker build -t burrow-connect:local -f deploy/connect/Dockerfile "https://github.com/xattribution/netspline.git"`, then use that name in the file with `pull_policy: never` under it.
- **Commands** go through **System → Shell**. For another person's login: `sudo docker exec $(sudo docker ps -qf name=connect) /burrow-connect invite`
- **Back up while it runs:** `umask 077; sudo docker exec $(sudo docker ps -qf name=connect) /burrow-connect backup - > connect-$(date +%F).db`

## DNS

| Name | Type | Value |
|---|---|---|
| `connect.example.com` | A (and AAAA if you have IPv6) | your server's address |
| `*.example-links.net` | A (and AAAA) | the same address |

For the public Netspline service the owner chose `connect.netspline.com` for the server and `eezg.net` for links, so the second record is `*.eezg.net`. Neither is set up yet. The website, `netspline.com`, needs a record of its own. Once the server answers, build the apps with `-ldflags "-X main.connectURL=https://connect.netspline.com"`. Build the container image with the same setting, because a join code leaves the address out when it is the app's default. Until then no build has a default server.

Use plain DNS records. A proxy in front, like Cloudflare's orange cloud, ends TLS itself, which breaks share links.

**Why a second domain for links?** People's own files are served under it. On the server's domain, a shared web page could interfere with the server's cookies, and one abuse report could take your sign-in page offline. The server refuses a links domain that contains its own address.

## Certificates and share links

| Setup | Server's own address | Share links |
|---|---|---|
| **Default.** This server has port 443 and gets its certificate from Let's Encrypt | works | **work** |
| Your own certificate files (`BURROW_CONNECT_TLS_CERT`, `BURROW_CONNECT_TLS_KEY`), port 443 | works | **work** |
| Plain HTTP behind a reverse proxy (`BURROW_CONNECT_HTTP_ADDR`) | works | **don't work** |
| A proxy that passes TCP on by name (nginx `stream` with `ssl_preread`, HAProxy in TCP mode) to port 47833 | works | **work**, but every visitor seems to come from the proxy |

Share links need the visitor's TLS connection to arrive here unopened, because the certificate and its key are on the device. Each device gets its own certificate from Let's Encrypt through this server, using only port 443.

**Behind an HTTP proxy**, set `BURROW_CONNECT_HTTP_ADDR=:47834`, publish that port to the proxy only, and add the proxy's address to `BURROW_CONNECT_TRUSTED_PROXIES`. The proxy must pass on the `Host` header unchanged, pass on WebSockets (apps up to 0.1.1 also need the `burrow-tunnel/1` upgrade), not buffer, and wait at least 10 minutes. For nginx:

```nginx
location / {
    proxy_pass http://127.0.0.1:47834;
    proxy_http_version 1.1;
    proxy_set_header Host $http_host;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection $connection_upgrade;   # map $http_upgrade $connection_upgrade { default upgrade; '' close; }
    proxy_buffering off;
    proxy_request_buffering off;
    client_max_body_size 0;
    proxy_read_timeout 600s;
    proxy_send_timeout 600s;
}
```

**With Nginx Proxy Manager**, add a proxy host for the server's name: scheme `http`, port 47834, **Websockets Support** on (the tunnel needs it), a certificate on the SSL tab, and this on the Advanced tab:

```nginx
proxy_buffering off;
proxy_request_buffering off;
client_max_body_size 0;
proxy_read_timeout 600s;
proxy_send_timeout 600s;
```

The proxy can be a small rented server that reaches your home through a VPN such as Tailscale. Then nothing at home is open to the internet.

**Codes for sending files** work with either kind of address, also behind an HTTP proxy. To let the files go straight from one computer to the other, publish UDP port **3478** as well, and forward it to this server: over it the server only tells each side its public address. If the server's name leads to a proxy service such as Cloudflare, set `BURROW_CONNECT_STUN` to a name that leads to this machine. Without the port everything still arrives, through this server.

**One name for this server and a self-hosted Burrow.** The two use the same path only for `/send/`, which belongs to this server here, so one name can serve both. On the same proxy host, add three custom locations, `/s/`, `/api/d` and `/assets/`, that go to Burrow's public port (`https`, 47824). Share links, upload links and paired phones then work under this name as well as under Burrow's own, whose proxy host stays as it is. New links keep the address set in Burrow's settings. Leave Burrow's web UI off on its public port: this server's pages take its place under the shared name.

**Before opening share links to many people**, know Let's Encrypt's limit: 50 new certificates per registered domain a week, so 50 new devices a week. Ask them for a higher limit early. Also ask for a private entry for your links domain in the [Public Suffix List](https://publicsuffix.org/submit/), so browsers keep different people's links apart.

## Logins

With neither Google nor Apple set up, people sign in with a username and password. While nobody has one, the log ends with a link and a setup key each time the server starts. Whoever opens it makes the first login. The key works once.

Nobody can sign up by themselves. These print a link that works once, for 24 hours, also while the server runs:

| For | Command |
|---|---|
| one more person | `docker compose exec connect /burrow-connect invite` |
| a forgotten password | `docker compose exec connect /burrow-connect reset-password <username>` |

Send the link only to the person it's for. Each login is its own account, with its own devices. People who share one account share the login.

A username has 2 to 64 letters, digits or `. _ - @ +`. A password has at least 10 characters. People change theirs on the account page of the server. A new password signs out other browsers, and devices stay connected.

**A stolen password doesn't open files.** A device still has to approve the new one, or a recovery code be used. It does let someone delete the account from this server or, if no computer or phone was on for a day, start the device list over. [docs/CONNECT.md](../../docs/CONNECT.md#usernames-and-passwords) has the whole list.

**Next to Google or Apple**, set `BURROW_CONNECT_PASSWORDS=1`. `0` turns passwords off. A server with payments doesn't take them.

**To stop using Google and keep your account:** set `BURROW_CONNECT_PASSWORDS=1`, sign in on the account page with Google, and add a username there. After that you can remove the Google settings. Your devices stay as they are. Everyone else on the server has to do the same first, or they can't sign in anymore.

## Google

Optional.

1. Open [Google Cloud Console](https://console.cloud.google.com/) and create a project.
2. Go to **Google Auth Platform** and set up the consent screen: **External**, your app's name, your email address. Under **Data access** add the scopes `openid` and `.../auth/userinfo.email`. Nothing else is needed.
3. Under **Clients**, create a client of type **Web application**. Add this **Authorized redirect URI**:
   ```
   https://connect.example.com/signin/google/callback
   ```
4. Copy the client ID and secret into `.env` as `BURROW_CONNECT_GOOGLE_CLIENT_ID` and `BURROW_CONNECT_GOOGLE_CLIENT_SECRET`.
5. Under **Audience**, publish the app. Until you do, only the test users you list can sign in.

## Apple

Optional. Needs a paid Apple Developer membership.

1. In [Certificates, Identifiers & Profiles](https://developer.apple.com/account/resources/identifiers/list), create an **App ID** with **Sign in with Apple** turned on.
2. Create a **Services ID**, for example `com.example.connect`. Turn on **Sign in with Apple**, choose **Configure**, pick the App ID, and enter:
   - Domain: `connect.example.com`
   - Return URL: `https://connect.example.com/signin/apple/callback`
3. In the App ID's Sign in with Apple settings, set the **Server-to-Server Notification Endpoint** to `https://connect.example.com/signin/apple/notify`.
4. Under **Keys**, create a key with **Sign in with Apple**, and download the `.p8` file. Apple lets you download it once. Save it as `secrets/apple.p8`, readable by the container: `sudo chown 65532 secrets/apple.p8 && sudo chmod 400 secrets/apple.p8`.
5. Fill in `.env`:
   ```
   BURROW_CONNECT_APPLE_SERVICES_ID=com.example.connect
   BURROW_CONNECT_APPLE_TEAM_ID=<ten characters, at the top right of the page>
   BURROW_CONNECT_APPLE_KEY_ID=<ten characters, shown with the key>
   BURROW_CONNECT_APPLE_KEY_FILE=/run/secrets/apple.p8
   ```

Signing in with Google and with Apple makes two accounts, even with the same email address. On the account page, a username can be added to either.

## Payments with Stripe

Skip this unless you charge for the service. Without it there are no plans and no limits.

1. In Stripe, create a product with two recurring prices, monthly and yearly. Copy their IDs (`price_…`).
2. Turn on the [customer portal](https://dashboard.stripe.com/settings/billing/portal). Allow changing the card and canceling.
3. Under **Settings → Payments → Checkout**, limit customers to one subscription.
4. Create a **restricted key** with write access to Customers, Checkout Sessions, Subscriptions and Customer portal.
5. Add a webhook to `https://connect.example.com/v1/stripe/webhook` with these events: `checkout.session.completed`, `customer.subscription.created`, `customer.subscription.updated`, `customer.subscription.deleted`, `customer.subscription.paused`, `customer.subscription.resumed`. Copy its signing secret (`whsec_…`).
6. Fill in the `BURROW_CONNECT_STRIPE_…` lines, the price texts, and `OPERATOR`, `CONTACT` and `LEGAL_DATE` in `.env`.

An account starts with 30 free days. A failed payment changes nothing for 7 days. When a plan has ended, the relay, tunnels and share links stop. The device list and events go on, so devices still reach each other at home. An account over its monthly traffic is slowed down, not cut off.

## Limits

| What | Default |
|---|---|
| Traffic per account and month | no limit, or 100 GB with Stripe, then 5 Mbit/s |
| Requests per address | 300 at once, then 20 a second. An IPv6 /64 counts as one address |
| Sign-in steps and typed codes per address | 40 at once, then 15 a minute |
| Wrong passwords and keys per address | 10 at once, then 2 a minute |
| Wrong passwords per username, from all addresses | 30 at once, then 6 a minute. A browser that signed in before has its own 10 |
| Requests per device | 200 at once, then 10 a second. Relayed: 1,000, then 100 a second |
| Open connections | 512 per address, 20,000 in all |
| Streams | 64 relayed requests and 128 visitors per device, 512 per account |

Only the first line has settings. The rest are in `internal/broker/config.go`.

## What the server stores

In `/data/connect.db`:

- For each account: the ID that Google or Apple gives the person, their email address, when the account was made, and with Stripe the customer ID, subscription ID, plan state and dates
- For each login: the username, and a bcrypt hash of the password. For an invitation or a new password: a hash of the key, for a day
- For each device: its public keys, its kind (such as "windows"), its random share hostname, and when it was added, signed in and was last seen
- The signed device list. It holds public keys, kinds, times and keys encrypted to the devices
- The device's name and addresses, encrypted with a key only the devices have
- Requests to join, with the IP address they came from. They expire after ten minutes and are deleted within the hour
- Relayed bytes per account and month, for 13 months
- Browser sign-ins on the account page, as hashes, for 12 hours
- IDs of handled Stripe events, for 60 days

In `/data/certs`: the server's own certificate and key.

**In memory only:** sign-ins under way, and IP addresses for as long as rate limits need them. **Never:** request logs, file names, paths, or contents. The log has starts, stops and errors. While nobody has a login, it also has the setup key. Errors don't name people, except that two billing messages name an account ID, so you can find it in Stripe.

Removed devices are deleted after 30 days, and so are devices that signed in but were never approved. Deleting an account deletes all of the above at once, except in your backups. Stripe keeps its own payment records. Someone who deletes an account and signs in again gets a new free trial.

## Everyday tasks

| Task | Command (in `deploy/connect`) |
|---|---|
| Back up | `umask 077; docker compose exec -T connect /burrow-connect backup - > connect-$(date +%F).db` |
| Update | `git pull && docker compose build --build-arg VERSION=$(git rev-parse --short HEAD) && docker compose up -d` |
| Logs | `docker compose logs -f` |
| Let one more person make a login | `docker compose exec connect /burrow-connect invite` |
| Set a new password for someone | `docker compose exec connect /burrow-connect reset-password <username>` |
| Turn off a share hostname after an abuse report | `docker compose exec connect /burrow-connect block-host <hostname>` |
| Turn it on again | `docker compose exec connect /burrow-connect unblock-host <hostname>` |

Keep backups somewhere else, and keep them private: they hold email addresses, usernames and password hashes. **Losing the database doesn't lose anyone's files**, but every device would have to sign in and be approved again.

**Restore:**

```bash
docker compose down
docker compose run --rm -T connect restore - < connect-<date>.db
docker compose up -d
```

The database it replaces stays in the volume as `connect.db.before-restore`.

Restoring an old backup brings back an old device list. Devices that have seen a newer one refuse it, because that is also what an attack looks like. Back up often, and restore the newest copy.

## Try it on your own computer

```bash
BURROW_CONNECT_DEV=1 BURROW_CONNECT_DATA=./connect-data go run ./cmd/burrow-connect
```

This listens on `http://127.0.0.1:47834` with a sign-in that has no password. It refuses to run on any other address. Sign in as different people by adding `&as=name@example.com` to a `/signin/dev?…` address.

## For an AI agent setting this up

Follow the steps in order. Don't go on until a step's check passes. Ask the person only for what is marked **ASK**.

1. **ASK** for the server's domain (`CONNECT`), the separate links domain (`LINKS`, may be empty), and whether a username and password is fine for signing in. It needs nothing else, so suggest it. Google or Apple are for people who want them. Never ask for a password or have a secret pasted into the chat. Tell them which file or page to put it in.
2. Check the machine: `docker compose version` works, and nothing uses port 443 (`sudo ss -ltnp 'sport = :443'` prints no listener). If something does, stop and tell the person. Don't stop their web server.
3. Get the code: `git clone https://github.com/xattribution/netspline.git && cd burrow/deploy/connect && cp .env.example .env && chmod 600 .env && mkdir -p secrets`.
4. Find the public address: `curl -4 https://api.ipify.org`. Have the DNS records for `CONNECT` and `*.LINKS` made, pointing to it. Check: `dig +short CONNECT` and `dig +short test.LINKS` both print that address. New records can take a few minutes.
5. Set `BURROW_CONNECT_URL=https://CONNECT` and, if there is one, `BURROW_CONNECT_LINKS_DOMAIN=LINKS` in `.env`.
6. Skip this for a username and password. Otherwise **ASK** the person to do the [Google](#google) or [Apple](#apple) steps, since those need their account. Give them the exact redirect address: `https://CONNECT/signin/google/callback` or `https://CONNECT/signin/apple/callback`. They write the values into `.env` themselves.
7. Leave everything else in `.env` empty unless the person asked for payments or a proxy.
8. Build and check: `docker compose build && docker compose run --rm connect check`. Check: it prints `The settings are complete.` and the ways to sign in. Otherwise it lists every problem by setting name. Fix them and repeat.
9. Start: `docker compose up -d`. Check: within a minute, `docker compose ps` says `healthy`.
10. Check from outside: `curl -fsS https://CONNECT/v1/config` prints JSON whose `providers` and `links_domain` match the settings. If it fails on the certificate, port 443 isn't reachable from the internet, or the DNS record is wrong or proxied. Fix that before trying again, because Let's Encrypt limits failed attempts.
11. **ASK** the person to open the link in the last line of `docker compose logs connect` and make their username and password there. They type it into the page, not into the chat. Check: `docker compose exec connect /burrow-connect invite` no longer says that nobody has a login. With only Google or Apple, ask them to open `https://CONNECT/signin` instead. Right after setup, "You don't have a Netspline account yet" is the correct result there: it proves that signing in works.
12. Set up a daily backup with the backup command above, copied to another machine. Check that the copy exists and isn't empty.
13. Tell the person: on each device, choose **Use my own server** on the app's first screen and type `CONNECT`; where backups go; and how to update. Containers join with a code from **Devices > Add device**, or get `BURROW_CONNECT_URL=https://CONNECT`.
