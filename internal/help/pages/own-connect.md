---
title: Run your own Connect server
about: The server that lets your devices find each other, on your own machine and address. No plan, no payment, no one else involved.
for: connect, computer, android
words: self host, selfhosted, vps, docker, own server, private server, connect server setup, dns, lets encrypt, reverse proxy, nginx, truenas, change server, backup server
related: own-connect-settings, trouble-server, security, add-nas
---

{connect} is the server in the middle. It signs people in, keeps each account's signed list of devices, and passes sealed data along when two devices have no direct way. It never holds files, and it can't read what it passes on.

You can use the one {app} comes with, if it has one, or run your own. Everything works the same. The apps are the same too.

## Tell your devices about it

Do this on each computer before you sign in.

1. On the first screen, choose **Use my own server**. If a server is set already, the button says **Change server**.
2. Type its address, such as `connect.example.com`. You get it from the person who runs it.
3. Choose **Use this server**.

   ![The window Use my own server with a field for the address](own-dialog)

{app} asks the server whether it's one. After that the first screen says **Signing in to** and its name. **Use {app}** goes back to the one {app} comes with.

![The first screen after choosing a server: Signing in to, and its name](own-start)

On a phone it's the same: tap **Use my own server** on the first screen. A container on a NAS takes the address from the setup file: a [join code](join-code) names its server by itself.

**Settings** shows it as **Server**. To change it later, sign out first.

## Set one up

You need:

- A machine that's always on, with Docker, whose port **443** can be reached from the internet. A small rented server with 1 CPU and 512 MB of memory is enough
- A domain name for it, such as `connect.example.com`
- For links to other people: a **second** domain, such as `example-links.net`
- A Google or Apple developer account. Google's is free

Then:

1. Point the names at the server's public address: an A record for `connect.example.com`, and one for `*.example-links.net`. Use plain DNS records without a proxy in front.
2. Get the files:

   ```
   git clone https://github.com/xattribution/burrow.git
   cd burrow/deploy/connect
   cp .env.example .env && chmod 600 .env && mkdir -p secrets
   ```

3. Set up Google or Apple as below, and put the values in `.env`.
4. In `.env`, set `BURROW_CONNECT_URL=https://connect.example.com`, and `BURROW_CONNECT_LINKS_DOMAIN=example-links.net` if you want links. [All settings](own-connect-settings) has the rest.
5. Check and start:

   ```
   docker compose build
   docker compose run --rm connect check
   docker compose up -d
   ```

   The check says **The settings are complete.** or lists everything that's wrong at once.
6. Open your address in a browser. The first visit takes a few seconds, while the server gets its certificate.

> **Why a second domain?** People's own files are shown under it. On the server's own domain, a shared web page could interfere with signing in.

### Sign-in with Google

1. In the Google Cloud console, make a project and set up the consent screen as **External**. The only permission it needs is the email address.
2. Under **Clients**, make one of type **Web application**. The redirect address is `https://connect.example.com/signin/google/callback`.
3. Put its ID and secret into `BURROW_CONNECT_GOOGLE_CLIENT_ID` and `BURROW_CONNECT_GOOGLE_CLIENT_SECRET`.
4. Publish the app under **Audience**. Until then only the test users you list can sign in.

### Sign-in with Apple

This needs a paid Apple Developer membership. Make an App ID with **Sign in with Apple**, a Services ID with the return address `https://connect.example.com/signin/apple/callback`, and a key. Fill in the four `BURROW_CONNECT_APPLE_…` settings and save the key file as `secrets/apple.p8`.

Google and Apple make two separate accounts, even with the same email address.

## Behind a reverse proxy

| How port 443 gets to the server | Signing in and devices | Links for other people |
|---|---|---|
| The server has port 443 itself | works | work |
| A proxy that passes TCP on by name to port 47833 | works | work |
| An HTTP proxy, with `BURROW_CONNECT_HTTP_ADDR` | works | **don't work** |

Links need the visitor's encrypted connection to arrive unopened, and an HTTP proxy opens it. The proxy has to keep the `Host` header, allow WebSockets or upgrades, not buffer, and wait at least ten minutes. The file `deploy/connect/README.md` in the source has the exact lines for nginx and Nginx Proxy Manager, and a file for TrueNAS.

## Look after it

Run these in `deploy/connect`:

| Task | Command |
|---|---|
| Back up | `umask 077; docker compose exec -T connect /burrow-connect backup - > connect-$(date +%F).db` |
| Update | `git pull && docker compose build && docker compose up -d` |
| Read the log | `docker compose logs -f` |
| Stop someone's links after a complaint | `docker compose exec connect /burrow-connect block-host <hostname>` |

To restore, stop it with `docker compose down`, run `docker compose run --rm -T connect restore - < connect-<date>.db`, and start it again. The database it replaces is kept as `connect.db.before-restore`.

Keep backups private, because they hold email addresses. If you lose the database, nobody loses files, but every device has to sign in and be approved again.

Always restore the newest backup. Devices that have seen a newer list refuse an old one, because that is what an attack looks like too.

## What happens behind it

It's one program and one SQLite file. It keeps for each account the address, the signed device list with public keys, when devices were last on, and how much was passed along. Device names and home addresses are stored sealed. There is no log of requests or file names. [How it's protected](security) has more.

## If something goes wrong

See [your own server](trouble-server) under troubleshooting. It has every message with what to do.
