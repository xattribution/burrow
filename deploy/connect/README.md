# Run your own Connect server

The Connect server, which the app calls Netspline Connect, lets a person's devices find each other. People sign in there with a username and password, or with Google or Apple, and it keeps the signed list of devices for each account. When two devices can't reach each other directly, their encrypted traffic goes through it. It also passes visitors of a share link on to the device that has the file.

It can't read any of that traffic or add a device to an account. [docs/CONNECT.md](../../docs/CONNECT.md) explains why.

The server is one program with one SQLite file, and a small rented server with 1 CPU and 512 MB of memory is enough to start with. The internet connection matters most, because relayed files and share downloads come in and go out again through it.

## What you need

- A machine with Docker whose port **443** can be reached from the internet
- A domain name for the server, like `connect.example.com`
- A second domain, like `example-links.net`, if you want share links

You make a username and password when you first open the server. Signing in with [Google](#google) or [Apple](#apple) is optional.

## Quick start

```bash
git clone https://github.com/xattribution/netspline.git
cd netspline/deploy/connect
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
4. Open the link in the last line of the log, and choose a username and password there. They are your [login](#logins). The first visit takes a few seconds while the server gets its certificate.
5. On each device, open the app, choose **Use my own server** on the first screen, type your address and sign in. A container has no first screen, so add it with a join code from **Devices > Add device**, which includes the address of your server. You can also set `BURROW_CONNECT_URL` to your address before you start the container.

## On TrueNAS at home

If the server is only for your own devices, you can run it on your NAS. If other people will use it too, a rented server is better, because their sign-ins and traffic then don't go through your home connection or depend on it.

[truenas-app.yaml](truenas-app.yaml) contains the whole app, for a NAS behind a reverse proxy you already have.

1. In the file, change the address to the one you want, like `https://connect.example.com`.
2. Open **Apps → Discover Apps → ⋮ → Install via YAML**, name it `connect`, and paste the file.
3. Point that address at port **47834** of the NAS in your proxy, [as below](#certificates-and-share-links).
4. Open the app's **Logs** in TrueNAS and open the link in the last line, where you choose a username and password. If the address doesn't open yet, fix the proxy first. The link stays the same until it is used.
5. On your devices, choose **Use my own server** and type the address.

All data is in the volume `data`, which TrueNAS keeps when you update or stop the app. If you want your snapshots to cover it, make a dataset that user 568 owns, add `user: "568:568"` under `restart`, and put its path in place of `data`, as in `- /mnt/pool/apps/connect:/data`.

`BURROW_CONNECT_TRUSTED_PROXIES` lists the private networks where a proxy at home can be, so that the limits count each visitor and not the proxy. If people you don't trust can reach port 47834, put only the proxy's address there.

### Without a proxy on TrueNAS

TrueNAS uses port 443 itself, but the app can listen on 47833 and get its own certificate.

| Your router's port 443 | Do this | Links from other devices |
|---|---|---|
| goes to a reverse proxy | use the file as it is | don't work |
| is free | forward it to the NAS, port **47833**. In the file, publish `47833:47833`, and leave out `BURROW_CONNECT_HTTP_ADDR` and `BURROW_CONNECT_TRUSTED_PROXIES` | work |
| goes to a proxy that can pass TCP on by name | the same, and pass this server's name on to port 47833 | work |

If your devices can't open the address while they are at home, your router doesn't send requests for its own public address back into your network. You can give the name the NAS's local address in your home DNS, but that works only if port 443 answers there too, so it is easiest with the proxy.

### Everyday tasks on TrueNAS

You run these commands in **System → Shell**.

- To update, pull the image with `sudo docker pull ghcr.io/xattribution/netspline:connect-preview`, then **Stop** and **Start** the app.
- To let another person make a login, run `sudo docker exec $(sudo docker ps -qf name=connect) /burrow-connect invite`
- To back up while it runs, use `umask 077; sudo docker exec $(sudo docker ps -qf name=connect) /burrow-connect backup - > connect-$(date +%F).db`
- To use your own image, run `sudo docker build -t burrow-connect:local -f deploy/connect/Dockerfile "https://github.com/xattribution/netspline.git"`. Then put that name in the file, with `pull_policy: never` under it.

## DNS

| Name | Type | Value |
|---|---|---|
| `connect.example.com` | A (and AAAA if you have IPv6) | your server's address |
| `*.example-links.net` | A (and AAAA) | the same address |

Use plain DNS records. A proxy in front of the server, like Cloudflare's orange cloud, opens the encrypted connection itself, and share links then don't work.

Share links need a second domain because people's own files are served under it. On the server's domain, a shared web page could interfere with the server's cookies, and one abuse report could take your sign-in page offline. The server refuses a links domain that contains its own address.

If you build the apps yourself, you can set your server as the default, so that they don't ask for it. Give the desktop app and the container image the same address with `-ldflags "-X main.connectURL=https://connect.example.com"`. A join code leaves the address out when it is the app's default.

## Certificates and share links

| Setup | Server's own address | Share links |
|---|---|---|
| This server has port 443 and gets its certificate from Let's Encrypt (the default) | works | work |
| Your own certificate files (`BURROW_CONNECT_TLS_CERT`, `BURROW_CONNECT_TLS_KEY`), port 443 | works | work |
| Plain HTTP behind a reverse proxy (`BURROW_CONNECT_HTTP_ADDR`) | works | don't work |
| A proxy that passes TCP on by name (nginx `stream` with `ssl_preread`, HAProxy in TCP mode) to port 47833 | works | work, but every visitor seems to come from the proxy |

Share links need the visitor's TLS connection to arrive unopened, because the certificate and its key are on the device that has the file. Each device gets its own certificate from Let's Encrypt through this server, for which only port 443 is needed.

### Behind an HTTP proxy

Set `BURROW_CONNECT_HTTP_ADDR=:47834`, let only the proxy reach that port, and add the proxy's address to `BURROW_CONNECT_TRUSTED_PROXIES`. The proxy has to pass on WebSockets and the unchanged `Host` header, must not buffer, and has to wait at least 10 minutes. Apps up to 0.1.1 also need the `burrow-tunnel/1` upgrade. For nginx, use this:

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

In Nginx Proxy Manager, add a proxy host for the server's name with the scheme `http` and port 47834. Turn on **Websockets Support**, which the tunnel needs, and choose a certificate on the SSL tab. Put this on the Advanced tab:

```nginx
proxy_buffering off;
proxy_request_buffering off;
client_max_body_size 0;
proxy_read_timeout 600s;
proxy_send_timeout 600s;
```

The proxy can also be a small rented server that reaches your home through a VPN such as Tailscale, so that you don't have to open a port at home.

### Codes for sending files

Codes for sending files work with either kind of address, also behind an HTTP proxy. The files go through this server unless you also publish UDP port **3478** and forward it here, which lets them go directly from one computer to the other. The server uses that port only to tell each side its public address. If the server's name leads to a proxy service such as Cloudflare, set `BURROW_CONNECT_STUN` to a name that leads to this machine.

### One name for this server and a NAS with Netspline

Both can use the same name, because the only path they share is `/send/`, which belongs to this server here. On the same proxy host, add the three custom locations `/s/`, `/api/d` and `/assets/`, and point them to the public port of the NAS (`https`, 47824). Share links, upload links and paired phones then work under this name too. They also keep working under the NAS's own name, so leave its proxy host as it is.

New links keep the address set in the NAS's settings. Leave its web UI off on its public port, because this server's pages take its place under the shared name.

### Share links for many people

Let's Encrypt gives out 50 new certificates a week for each registered domain, so you can add 50 new devices a week. If you expect more, ask them early for a higher limit. Also ask for a private entry for your links domain in the [Public Suffix List](https://publicsuffix.org/submit/), so that browsers keep different people's links apart.

## Logins

If neither Google nor Apple is set up, people sign in with a username and password. Until somebody has a login, the log ends with a link and a setup key each time the server starts. The person who opens the link makes the first login, and the key works once.

After that, people need an invitation from you. These commands print a link that works once, for 24 hours. You can run them while the server is running.

| For | Command |
|---|---|
| one more person | `docker compose exec connect /burrow-connect invite` |
| a forgotten password | `docker compose exec connect /burrow-connect reset-password <username>` |

Send the link only to the person it is for. Each login is an account of its own with its own devices, so people who want to share an account have to share the login.

A username has 2 to 64 letters, digits or `. _ - @ +`, and a password has at least 10 characters. People can change theirs on the account page of the server. A new password signs out other browsers, but devices stay connected.

A stolen password isn't enough to open files, because one of the person's devices still has to approve the new one, or somebody has to enter a recovery code. With the password, someone can delete the account from this server, though. They can also start the device list over if no computer or phone was on for a day. [docs/CONNECT.md](../../docs/CONNECT.md#usernames-and-passwords) has the whole list.

If you use Google or Apple and also want usernames and passwords, set `BURROW_CONNECT_PASSWORDS=1`. Set it to `0` to turn passwords off. A server with payments doesn't accept passwords.

If you want to stop using Google and keep your account, set `BURROW_CONNECT_PASSWORDS=1`, sign in on the account page with Google, and add a username there. Everyone else on the server has to do the same, or they can't sign in anymore. After that you can remove the Google settings, and your devices stay as they are.

## Google

You need this only if people should sign in with Google.

1. Open [Google Cloud Console](https://console.cloud.google.com/) and create a project.
2. Go to **Google Auth Platform** and set up the consent screen: **External**, your app's name, your email address. Under **Data access** add only the scopes `openid` and `.../auth/userinfo.email`.
3. Under **Clients**, create a client of type **Web application**. Add this **Authorized redirect URI**:
   ```
   https://connect.example.com/signin/google/callback
   ```
4. Copy the client ID and secret into `.env` as `BURROW_CONNECT_GOOGLE_CLIENT_ID` and `BURROW_CONNECT_GOOGLE_CLIENT_SECRET`.
5. Under **Audience**, publish the app. Until you do, only the test users you list can sign in.

## Apple

You need this only if people should sign in with Apple. It takes a paid Apple Developer membership.

1. In [Certificates, Identifiers & Profiles](https://developer.apple.com/account/resources/identifiers/list), create an **App ID** with **Sign in with Apple** turned on.
2. Create a **Services ID**, for example `com.example.connect`. Turn on **Sign in with Apple**, choose **Configure**, pick the App ID, and enter:
   - Domain: `connect.example.com`
   - Return URL: `https://connect.example.com/signin/apple/callback`
3. In the App ID's Sign in with Apple settings, set the **Server-to-Server Notification Endpoint** to `https://connect.example.com/signin/apple/notify`.
4. Under **Keys**, create a key with **Sign in with Apple**, and download the `.p8` file. Apple lets you download it only once. Save it as `secrets/apple.p8` and let the container read it with `sudo chown 65532 secrets/apple.p8 && sudo chmod 400 secrets/apple.p8`.
5. Fill in `.env`:
   ```
   BURROW_CONNECT_APPLE_SERVICES_ID=com.example.connect
   BURROW_CONNECT_APPLE_TEAM_ID=<ten characters, at the top right of the page>
   BURROW_CONNECT_APPLE_KEY_ID=<ten characters, shown with the key>
   BURROW_CONNECT_APPLE_KEY_FILE=/run/secrets/apple.p8
   ```

If someone signs in once with Google and once with Apple, they get two accounts, even with the same email address. On the account page, they can add a username to either.

## Payments with Stripe

You need this only if you charge people for the service. Without it, there are no plans, and traffic has no limit.

1. In Stripe, create a product with two recurring prices, monthly and yearly. Copy their IDs (`price_…`).
2. Turn on the [customer portal](https://dashboard.stripe.com/settings/billing/portal). Allow changing the card and canceling.
3. Under **Settings → Payments → Checkout**, limit customers to one subscription.
4. Create a **restricted key** with write access to Customers, Checkout Sessions, Subscriptions and Customer portal.
5. Add a webhook to `https://connect.example.com/v1/stripe/webhook` with these events: `checkout.session.completed`, `customer.subscription.created`, `customer.subscription.updated`, `customer.subscription.deleted`, `customer.subscription.paused`, `customer.subscription.resumed`. Copy its signing secret (`whsec_…`).
6. Fill in the `BURROW_CONNECT_STRIPE_…` lines, the price texts, and `OPERATOR`, `CONTACT` and `LEGAL_DATE` in `.env`.

An account starts with 30 free days, and after a failed payment everything keeps working for 7 days. When a plan has ended, the relay, tunnels and share links stop. The device list and events continue, so devices still reach each other at home. If an account goes over its monthly traffic, it is slowed down but stays connected.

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

You can change the first one in the settings. The others are in `internal/broker/config.go`.

## What the server stores

The database `/data/connect.db` contains:

- For each account: the ID that Google or Apple gives the person, their email address, when the account was made, and with Stripe the customer ID, subscription ID, plan state and dates
- For each login: the username, and a bcrypt hash of the password. For an invitation or a new password: a hash of the key, for a day
- For each device: its public keys, its kind (such as "windows"), its random share hostname, and when it was added, signed in and was last seen
- The signed device list. It holds public keys, kinds, times and keys encrypted to the devices
- The device's name and addresses, encrypted with a key only the devices have
- Requests to join, with the IP address they came from. They expire after ten minutes and are deleted within the hour
- Relayed bytes per account and month, for 13 months
- Browser sign-ins on the account page, as hashes, for 12 hours
- IDs of handled Stripe events, for 60 days

The folder `/data/certs` contains the server's own certificate and key.

Sign-ins that aren't finished, and the IP addresses the limits need, are kept only in memory. The server doesn't store requests or the names, paths and contents of files.

The log contains starts, stops and errors, and the setup key until somebody has a login. Errors don't name people, but two billing messages contain an account ID so that you can find it in Stripe.

Devices that were removed, or that signed in but were never approved, are deleted after 30 days. When an account is deleted, everything about it is deleted at once, except in your backups and in Stripe's own payment records. Someone who deletes an account and signs in again gets a new free trial.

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

Keep backups on another machine, and keep them private, because they contain email addresses, usernames and password hashes. If you lose the database, nobody loses files, but every device has to sign in and be approved again.

To restore a backup, run this:

```bash
docker compose down
docker compose run --rm -T connect restore - < connect-<date>.db
docker compose up -d
```

The database it replaces stays in the volume as `connect.db.before-restore`.

An old backup brings back an old device list. Devices that have seen a newer list refuse it, because an attack would look the same. Back up often, and restore the newest copy.

## Try it on your own computer

```bash
BURROW_CONNECT_DEV=1 BURROW_CONNECT_DATA=./connect-data go run ./cmd/burrow-connect
```

The server then listens on `http://127.0.0.1:47834` and lets you sign in without a password. It refuses to run on any other address in this mode. To sign in as different people, add `&as=name@example.com` to a `/signin/dev?…` address.

## For an AI agent setting this up

Follow the steps in order, and continue only when the check of a step passes. Ask the person only where a step says **ASK**.

1. **ASK** for the server's domain (`CONNECT`), the separate links domain (`LINKS`, may be empty), and how people should sign in. Suggest a username and password, because Google and Apple need more setup. Never ask for a password or have a secret pasted into the chat. Tell the person which file or page to put it in.
2. Check the machine: `docker compose version` works, and nothing uses port 443 (`sudo ss -ltnp 'sport = :443'` prints no listener). If something does, tell the person and wait, and don't stop their web server.
3. Get the code: `git clone https://github.com/xattribution/netspline.git && cd netspline/deploy/connect && cp .env.example .env && chmod 600 .env && mkdir -p secrets`.
4. Find the public address: `curl -4 https://api.ipify.org`. Ask the person to make DNS records for `CONNECT` and `*.LINKS` that point to it, unless you can do that yourself. Check: `dig +short CONNECT` and `dig +short test.LINKS` both print that address. New records can take a few minutes.
5. Set `BURROW_CONNECT_URL=https://CONNECT` and, if there is one, `BURROW_CONNECT_LINKS_DOMAIN=LINKS` in `.env`.
6. Skip this step if people sign in with a username and password. Otherwise **ASK** the person to do the [Google](#google) or [Apple](#apple) steps, because they need their own account for that. Give them the exact redirect address: `https://CONNECT/signin/google/callback` or `https://CONNECT/signin/apple/callback`. They write the values into `.env` themselves.
7. Leave everything else in `.env` empty unless the person asked for payments or a proxy.
8. Build and check: `docker compose build && docker compose run --rm connect check`. Check: it prints `The settings are complete.` and the ways to sign in. If it lists problems by the name of the setting, fix them and run it again.
9. Start: `docker compose up -d`. Check: within a minute, `docker compose ps` says `healthy`.
10. Check from outside: `curl -fsS https://CONNECT/v1/config` prints JSON whose `providers` and `links_domain` match the settings. If it fails on the certificate, port 443 isn't reachable from the internet, or the DNS record is wrong or proxied. Fix that before trying again, because Let's Encrypt limits failed attempts.
11. **ASK** the person to open the link in the last line of `docker compose logs connect` and make their username and password there. They type it into the page, not into the chat. Check: `docker compose exec connect /burrow-connect invite` no longer says that nobody has a login. With only Google or Apple, ask them to open `https://CONNECT/signin` instead. Right after setup, "You don't have a Netspline account yet" is the correct result there, because it shows that signing in works.
12. Set up a daily backup with the backup command above, copied to another machine. Check that the copy exists and isn't empty.
13. Tell the person to choose **Use my own server** on the app's first screen on each device and type `CONNECT`. Containers join with a code from **Devices > Add device**, or with `BURROW_CONNECT_URL=https://CONNECT`. Also tell them where the backups go and how to update.
