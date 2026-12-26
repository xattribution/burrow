---
title: Run your own Connect server
about: The server that lets your devices find each other, on your own machine and address. No plan, no payment, no one else involved.
for: connect, computer, android
words: self host, selfhosted, vps, docker, own server, private server, connect server setup, dns, lets encrypt, reverse proxy, nginx, truenas, change server, backup server
related: own-logins, own-connect-settings, trouble-server, security, add-nas
---

{connect} is the server in the middle. It signs people in, keeps each account's signed list of devices, and passes sealed data along when two devices have no direct way. It never holds files, and it can't read what it passes on.

**Do you have a NAS with {server}, or want one?** Then you need no separate server: [one line](burrow-connect) turns it into both. This page is for a server without your files, such as a rented one.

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

Signing in needs nothing else: people get a username and a password. [Google](#sign-in-with-google) and [Apple](#sign-in-with-apple) are optional.

Then:

1. Point the names at the server's public address: an A record for `connect.example.com`, and one for `*.example-links.net`. Use plain DNS records without a proxy in front.
2. Get the files:

   ```
   git clone https://github.com/xattribution/netspline.git
   cd burrow/deploy/connect
   cp .env.example .env && chmod 600 .env && mkdir -p secrets
   ```

3. In `.env`, set `BURROW_CONNECT_URL=https://connect.example.com`, and `BURROW_CONNECT_LINKS_DOMAIN=example-links.net` if you want links. [All settings](own-connect-settings) has the rest.
4. Check and start:

   ```
   docker compose build
   docker compose run --rm connect check
   docker compose up -d
   ```

   The check says **The settings are complete.** and the ways to sign in, or lists everything that's wrong at once.
5. Read the log with `docker compose logs connect` and open the link near its end. There you [make the first login](own-logins#the-first-login). The first visit takes a few seconds, while the server gets its certificate.
6. On each device, [choose the server](#tell-your-devices-about-it) and sign in. For other people, [print an invitation](own-logins#invite-someone).

> **Why a second domain?** People's own files are shown under it. On the server's own domain, a shared web page could interfere with signing in.

### Sign-in with Google

Only if you want it. To keep usernames and passwords next to it, also set [`BURROW_CONNECT_PASSWORDS=1`](own-logins#turn-passwords-on-or-off).

1. In the Google Cloud console, make a project and set up the consent screen as **External**. The only permission it needs is the email address.
2. Under **Clients**, make one of type **Web application**. The redirect address is `https://connect.example.com/signin/google/callback`.
3. Put its ID and secret into `BURROW_CONNECT_GOOGLE_CLIENT_ID` and `BURROW_CONNECT_GOOGLE_CLIENT_SECRET`.
4. Publish the app under **Audience**. Until then only the test users you list can sign in.

### Sign-in with Apple

This needs a paid Apple Developer membership. Make an App ID with **Sign in with Apple**, a Services ID with the return address `https://connect.example.com/signin/apple/callback`, and a key. Fill in the four `BURROW_CONNECT_APPLE_…` settings and save the key file as `secrets/apple.p8`.

Google and Apple make two separate accounts, even with the same email address. A [username](password#add-a-username-to-the-account-you-have) can be added to either.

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
| Let one more person make a login | `docker compose exec connect /burrow-connect invite` |
| Set a new password for someone | `docker compose exec connect /burrow-connect reset-password <username>` |
| Stop someone's links after a complaint | `docker compose exec connect /burrow-connect block-host <hostname>` |

To restore, stop it with `docker compose down`, run `docker compose run --rm -T connect restore - < connect-<date>.db`, and start it again. The database it replaces is kept as `connect.db.before-restore`.

Keep backups private, because they hold email addresses, usernames and hashes of passwords. If you lose the database, nobody loses files, but every device has to sign in and be approved again.

Always restore the newest backup. Devices that have seen a newer list refuse an old one, because that is what an attack looks like too.

## What happens behind it

It's one program and one SQLite file. It keeps for each account the email address or the username with a hash of the password, the signed device list with public keys, when devices were last on, and how much was passed along. Device names and home addresses are stored sealed. There is no log of requests or file names. While nobody has a login, the log has the setup key. [How it's protected](security) has more.

## If something goes wrong

See [your own server](trouble-server) under troubleshooting. It has every message with what to do.
