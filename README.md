# Netspline

Every device's folders as one drive on all the others. Install an app, sign in, choose folders. Files go from device to device and are never stored on a server in between.

The server for your NAS adds instant search, share links with an expiry, a password or a list of people, files sent to you by link, and access for AIs that you limit to the folders you pick. It is one container.

| Runs on | |
|---|---|
| NAS or any Docker host | [Quick start](#quick-start) |
| Windows, Mac, Android | [Releases](https://github.com/xattribution/netspline/releases) |
| Linux, iPhone, iPad | Built from this repository, not published yet |

| To | Read |
|---|---|
| Understand how it works and what it promises | [`docs/CONNECT.md`](docs/CONNECT.md) |
| Run your own server with sign-in for your devices | [`deploy/connect/README.md`](deploy/connect/README.md) |
| Look something up | the wiki, at `/help` on every server. Its pages are in [`internal/help/pages`](internal/help/pages) |
| Try all of it on one computer | [Try Netspline](#try-netspline) |

The server's program began as **Burrow** and keeps that name inside: the command, the container, the `BURROW_…` settings and the state folder. The pages below still call it that.

## Quick start

**TrueNAS:** Apps → Discover Apps → ⋮ → **Install via YAML**, paste [`deploy/truenas-app.yaml`](deploy/truenas-app.yaml), set `user:` to the output of `id <username>` and the host paths to your own, and install. The app name must be lowercase. Then open `https://<truenas-ip>:47823`. The template puts the drop folder inside the library so uploads are searchable, which also means anyone with access to its parent folder can see them. Give those users **No access** on the drop folder if that's not what you want.

**Any Docker host:**

```bash
curl -fsSL https://raw.githubusercontent.com/xattribution/netspline/main/install.sh | sudo bash -s -- install /path/to/your/files
```

Burrow only speaks HTTPS. Until you give it a certificate it makes its own, so the browser asks you to accept it once. On first launch the web UI asks for the setup key printed in the container log, an admin username and password, the public address (for example `https://share.example.com`) and which top-level folders to index. That's all the setup there is. Add more people later under **Users**.

| Task | Command |
|---|---|
| Update | `curl -fsSL https://raw.githubusercontent.com/xattribution/netspline/main/install.sh \| sudo bash -s -- update` (see [Updating](#updating)) |
| Uninstall | `curl -fsSL https://raw.githubusercontent.com/xattribution/netspline/main/install.sh \| sudo bash -s -- uninstall` |
| Back up | `curl -fsSL https://raw.githubusercontent.com/xattribution/netspline/main/install.sh \| sudo bash -s -- backup` |
| Restore | `curl -fsSL https://raw.githubusercontent.com/xattribution/netspline/main/install.sh \| sudo bash -s -- restore ~/burrow/backups/<file>.db` |

On TrueNAS, back up with:

```bash
sudo docker exec $(sudo docker ps -qf name=burrow) burrow backup /state/backups/burrow-$(date +%F).db
```

The backup holds settings, users, links, link history, API tokens and the change log. The file index rebuilds itself from disk if it is ever lost.

## Updating

Every update is in place. Only the container is replaced. Everything Burrow keeps stays in the state folder: the database (settings, users, links, link history, API tokens, the change log), the TLS certificate and the thumbnails. Your files are never touched. When the new version starts, it upgrades the database by itself. Browser sessions, paired phones, share links and API tokens all carry on, with nothing to set up again.

Each build is also published under its own tag (`sha-<commit>`, and `1.2.3` for releases) at `ghcr.io/xattribution/netspline`, so you can always go back to the version you had. Older versions ignore what newer ones add to the database, so going back keeps your data too. To check which version runs, look at the bottom of **Settings**.

### TrueNAS

1. Back up (the command above).
2. **Apps → Installed → burrow.** If TrueNAS offers an update for it, choose ⋮ → **Update**.
3. If it doesn't (TrueNAS doesn't always notice a new image behind `:latest`), pull the image in **System → Shell**:
   ```bash
   sudo docker pull ghcr.io/xattribution/netspline:latest
   ```
   Then on the Apps page, **Stop** the app and **Start** it again, so it starts from the new image. If **Settings** still shows the old version, open **Edit** and **Save** without changes, which redeploys the app.

To go back: **Edit** the app and change the image line to the version you want, for example `ghcr.io/xattribution/netspline:sha-<commit>`, then **Save**. Versions up to 1.3.3 are at `ghcr.io/xattribution/burrow`. Set it back to `:latest` to follow new versions again.

### Any Docker host (install.sh)

```bash
curl -fsSL https://raw.githubusercontent.com/xattribution/netspline/main/install.sh | sudo bash -s -- update
```

It backs up the database to `~/burrow/backups/` first, takes the new `compose.yaml`, pulls the new image, restarts Burrow and waits until it answers. Then it prints the old and new versions and the command to go back. Put your own changes to the compose file (a writable folder, other ports) in `compose.override.yaml` next to it. Docker Compose merges that file in, and updates never touch it. If you edited `compose.yaml` itself, the update keeps your file and leaves the new one beside it as `compose.yaml.new`.

To go back or stay on one version, name it: `... | sudo bash -s -- update sha-<commit>`. `update latest` follows new versions again. To roll the data back too, restore the backup the update made: `... | sudo bash -s -- restore ~/burrow/backups/<file>-before-update.db`.

### Your own Compose file

In the folder with your compose file:

```bash
docker exec burrow burrow backup /state/backups/burrow-$(date +%F).db
docker compose pull && docker compose up -d
```

To go back, set `image:` to a version tag and run `docker compose up -d` again.

### docker run

Back up, `docker pull ghcr.io/xattribution/netspline:latest`, then `docker stop burrow && docker rm burrow`, and start it again with the same `docker run` command. The state folder must be mounted at `/state` as before, so nothing is lost.

### From source

Stop Burrow, run `git pull && go build -o burrow .`, and start it again with the same `BURROW_STATE`.

### Phones

A server update needs nothing on the phones: paired phones keep working. When there is a new APK, the app offers to install it the next time it opens. You can also check in Settings. New APKs are on the [Releases](https://github.com/xattribution/netspline/releases/latest) page too, and install over the old one.

### Updating to token settings

The first version with per-token MCP settings keeps every existing API token working as it was, plus one change: every tool now asks before each call in Claude Code. Tokens keep REST API access too. Narrow them under **Settings → MCP and API tokens → Edit**. If you go back to an older version, it ignores token settings, so tokens act without limits there until you update again.

## What it does

- **Search** matches every word as a substring of the full path, across every enabled library, as you type. `-word` excludes, `ext:pdf` and `type:video` filter. You can narrow by type, by library, or sort by newest or largest.
- **Browse** reads folders straight from disk, so listings are never stale. Images get cached thumbnails, with phone photos rotated correctly. PDFs, video, audio and text preview in place.
- **Share links** work for files or folders. Each link can have an expiry (1 hour to never, or a date), a password, a download limit, a note to the recipient, an optional custom name (`/s/taxes-for-mom`) and a QR code you can show or download as a PNG. Where [Burrow is the server for your devices](#all-your-devices-with-this-burrow-as-the-server) and Google or Apple sign-in is set up, a link can be limited to up to 50 email addresses, which people prove with that sign-in or a code by mail. Folder links let recipients browse subfolders and download everything as a .zip. Links can be turned off, turned back on or deleted.
- **Shared folders** are one link whose contents you keep changing. Add any file or folder from the library to it, and admins can also upload new files straight into it. Library items are linked live, not copied. The link, password and history stay the same, so the recipient just reopens it to see what's new. Admins can optionally let recipients add files too. Turn it off or let it expire when you're done, and deleting it can also delete its uploads.
- **File drops** (admins only) are upload-only links, like Nextcloud's file drop. Someone can send you files without seeing anything on the NAS. Uploads land in `/drop/<name>`, and duplicate names are renamed rather than overwritten. Files can be any size (**Settings → Link defaults** can set a limit), and an upload that breaks off, is paused or loses its page carries on from where it stopped for up to a week.
- **Nothing is copied.** A link or shared folder is a database row that points at library paths. A drop's or shared folder's upload folder is only created when the first file arrives, so making links never adds folders to your NAS.
- **Users** each get their own sign-in, two-factor, favorites, links, API tokens and phones. Admins see everything. Everyone else sees only the folders an admin grants them: **View**, **View and share**, **View and edit**, **View, edit and share**, or **No access** to carve a subfolder out of a folder they can see. Search, previews, zips, the change log, the overview, links and the phone app all follow those grants. A link stops working if its owner loses share access or the account is turned off.
- **Writable folders** take uploads, new folders, renames, moves and deletes, from the web UI and the phone app, where a user has edit access and the folder is [mounted writable](#writable-folders). In the web UI you can drag files and whole folders from your computer onto any folder to upload them, drag a row onto a folder or the path bar to move it, and drag a file out to your desktop to download it (Chrome and Edge). Moving a folder takes its permissions and links along. Deleting moves things to a trash that keeps them 30 days (**Recently deleted**).
- **Connected NAS** (admins, in **Settings**) adds another Burrow server or a plain SMB share (Windows, Synology, TrueNAS, Unraid) as an extra library. People reach it through the same folder access as any library. You can browse it, preview and stream files, upload, make folders, rename and delete it into a trash on that NAS, and drag files between it and your own libraries. Moving between libraries copies first and only then puts the original in **Recently deleted**. The passwords and tokens are stored encrypted in `remotes.key` in the state folder, apart from the database, and are never shown again. Search, share links and zip downloads cover this NAS's own libraries for now. To connect another Burrow, make an API token there (with API access on) and paste it with that Burrow's address, plus its certificate fingerprint if it uses the self-signed certificate.
- **Phone app** for Android: browse and search, preview, share links, save to the phone, and back up or sync folders both ways in the background. See [Phone app](#phone-app).
- **Activity** has two logs. One records files added, modified and deleted, kept for 180 days. The other records every link open, download, upload and wrong password, with the visitor's IP. Each user sees changes in their folders and activity on their own links.
- **Overview** charts size by library, size by file type and changes per day, counting only what you can see.
- **Favorites** pin files and folders to your sidebar.
- **MCP** endpoint at `/mcp` with tools for search, listing folders, file info, reading text files, recent changes, share links, shared folders and file drops, new folders, writing text files, moving, deleting to the trash, and index status. Tools act as the user who made the token, and each token sets which tools it offers, which folders it reaches, and whether Claude Code must ask before every call.

## Measured performance

These were measured on a test library of 250,000 files in 3,425 folders.

| Operation | Time |
|---|---|
| First full index | 26.6 s (about 9,400 files/s) |
| Rescan with nothing changed | 1.4 s |
| Search with a specific match (45 hits) | 10 ms |
| Search matching 6,300 files | 47 ms |
| Search matching 47,000 files (first 300 shown) | 76 ms |
| A file changed on disk → visible in search | about 2 s (live inotify) |
| Database size | 90 MB |
| Container image | 34 MB |
| Memory at idle / after indexing 250k files | 3.4 MB / 147 MB |

## Opening share links to the internet

Burrow listens on two ports, both HTTPS only:

| Port | Serves | Expose it? |
|---|---|---|
| 47823 | the whole app: web UI, API, MCP, share links | No. Keep it on your LAN |
| 47824 | share links (plus the few files their pages load) and the phone app | Yes, through your reverse proxy |

Everything else answers 404 on 47824: the web UI, the API, sign-in, setup, MCP and the health check. The phone app's requests all go to one path, `/api/d`, sealed end to end (see [How the phone connects](#how-the-phone-connects)). **Settings → Public port** can add the web UI or MCP to it, and both are off by default.

No reverse proxy? The phone app doesn't need one: see [Reach from anywhere](#reach-from-anywhere). Share links for people without the app still need the public port.

Nothing travels in plain text on any hop. Burrow terminates TLS 1.3 itself, preferring the hybrid post-quantum key exchange (X25519MLKEM768), so the hop from the proxy to Burrow is encrypted too. Plain HTTP on either port only ever gets a redirect to HTTPS (or, from a proxy, an error), never content. Pick one of the two Nginx Proxy Manager setups, or a Cloudflare tunnel.

### Option A: proxy host (recommended)

Nginx Proxy Manager holds the public certificate and re-encrypts to Burrow. Visitors' real addresses reach Burrow, so rate limits and logs are per visitor.

1. **Hosts → Proxy Hosts → Add:** your domain, **Scheme `https`**, your NAS address, **port 47824**. Turn on **Block Common Exploits**.
2. **SSL tab:** request a Let's Encrypt certificate, and turn on **Force SSL**, **HTTP/2** and **HSTS**.
3. Copy Burrow's certificate, `state/tls/burrow.crt`, into Nginx Proxy Manager's data folder as `burrow.crt`, so the proxy can check it's really talking to Burrow.
4. **Advanced tab:**
   ```nginx
   client_max_body_size 0;
   proxy_request_buffering off;
   proxy_read_timeout 3600s;
   proxy_ssl_verify on;
   proxy_ssl_trusted_certificate /data/burrow.crt;
   proxy_ssl_name burrow;
   proxy_ssl_server_name on;
   proxy_ssl_protocols TLSv1.3;
   ```
5. Tell Burrow which address the proxy connects from, so it trusts the proxy's `X-Forwarded-For`: `BURROW_TRUSTED_PROXIES=<proxy address>` (loopback is trusted by default, nothing else). If you skip this, Settings shows the address and the line to add once the proxy has connected, and the log has a reminder.

The proxy decrypts and re-encrypts, so the proxy machine handles plaintext in memory. Post-quantum key exchange at the proxy needs an Nginx built with OpenSSL 3.5 or newer; with older builds the proxy's hops use X25519, which is strong but classical.

### Option B: stream (TCP pass-through)

Nginx Proxy Manager forwards raw TCP and never sees plaintext. TLS runs end to end between the visitor and Burrow, with post-quantum key exchange for any current browser.

1. Give Burrow a certificate for your domain: `BURROW_TLS_CERT=/path/fullchain.pem` and `BURROW_TLS_KEY=/path/privkey.pem`, from any ACME client (for example a DNS-challenge certificate from TrueNAS or acme.sh). Burrow reloads the files when they change, so renewals need no restart.
2. **Streams → Add:** an incoming port (for example 8443; 443 is taken by proxy hosts), forwarding to your NAS address, port 47824, TCP.
3. Set the public address in Burrow to `https://share.example.com:8443`.

With a stream Burrow sees every visitor as the proxy's address, so its guessing limits apply to everyone together: someone hammering random links can block link pages for everyone for 15 minutes.

### Option C: Cloudflare tunnel

`cloudflared` runs beside Burrow and keeps a connection to Cloudflare open, so no port has to be forwarded. One tunnel takes both names: the one for share links, and the one in `BURROW_SERVE_CONNECT` if [this Burrow is the server for your devices](#all-your-devices-with-this-burrow-as-the-server).

1. In the Cloudflare dashboard, **Networking → Tunnels → Create a tunnel**, and copy its token.
2. Copy `state/tls/burrow.crt` (only this file, the key lies beside it) into a folder for `cloudflared`, and run it as a second app:
   ```yaml
   services:
     cloudflared:
       image: cloudflare/cloudflared:latest
       restart: unless-stopped
       command: tunnel --no-autoupdate run
       environment:
         TUNNEL_TOKEN: <your token>
       volumes:
         - /mnt/pool/apps/cloudflared:/certs:ro
   ```
3. **Routes → Add route → Published application**, once for each name, both with the service URL `https://<NAS address>:47824`. Set **Origin Server Name** to `burrow` and **CA Pool** to `/certs/burrow.crt`, so `cloudflared` checks Burrow's certificate. Leave **HTTP Host Header** empty: the name decides what Burrow serves. In a `config.yml` the same is:
   ```yaml
   ingress:
     - hostname: share.example.com
       service: https://192.168.1.20:47824
       originRequest: { originServerName: burrow, caPool: /certs/burrow.crt }
     - hostname: netspline.example.com
       service: https://192.168.1.20:47824
       originRequest: { originServerName: burrow, caPool: /certs/burrow.crt }
     - service: http_status:404
   ```
   `noTLSVerify` works too. The connection stays encrypted, but `cloudflared` then believes whoever answers at that address. With both on one machine that traffic never leaves it; on two machines, use the check.
4. Open one of the names once. **Settings → Name your proxy** on the LAN port then shows the address `cloudflared` comes from and the line for `BURROW_TRUSTED_PROXIES`. Add it and start the container again. Without it all visitors count as one.
5. At Cloudflare, keep **WebSockets** on, **Bot Fight Mode** off (it can take the apps for robots), and put no Access login and no "cache everything" rule on these names.

**What Cloudflare can see:** it ends TLS, so it can read what is opened in a browser or through a link, and the passwords typed there. What goes between devices and the NAS in the apps, and everything from a paired phone, is sealed end to end and stays unreadable as it passes. But whoever has your password or browser session can sign in as you and open your devices' files in the web UI, and Cloudflare sees both when you use a browser under these names. Burrow marks every private answer so that Cloudflare keeps no copy and doesn't change it.

Computers need an app version that opens its tunnel as a WebSocket. Version 0.1.1 doesn't, so it can't be reached through Cloudflare; it still works through a proxy like Option A. Cloudflare refuses requests over 100 MB, which Burrow's uploads stay below, and its [terms](https://www.cloudflare.com/service-specific-terms-application-services/) ask for a paid service for video and other large files. More in the wiki, under **Reach your server through a Cloudflare tunnel**.

### Check it from the outside

```bash
docker run --rm ghcr.io/xattribution/netspline verify-public https://share.example.com https://share.example.com/s/<a link id>
```

It reports the certificate, the TLS version and key exchange, whether plain HTTP serves anything, whether the web UI, API or MCP can be reached, a set of path-traversal attempts, and a share page's security headers. It exits non-zero on any failure.

For the strictest setup, `BURROW_TLS_PQ_ONLY=true` refuses clients without post-quantum key exchange. Older browsers and phones then can't open links at all, so it's off by default.

## Phone app

The Android app reaches Burrow at home and away. Download the APK from [Releases](https://github.com/xattribution/netspline/releases/latest) on the phone and open it to install. After that, the app finds new versions by itself and asks before installing them. It checks the download against the release's SHA256SUMS, and Android only installs an update signed with the same key.

**Pair it:** in Burrow's web UI open **Settings → Phones → Pair a phone**, then in the app tap **Scan the code**. The code works once and expires after 10 minutes. It carries two addresses: the public address (**Settings → Public address**) and the home address (**Settings → Home address for phones**, or the address your browser used). On Wi-Fi the app tries the home address first, and the public one everywhere else.

What it does:

- **Files:** browse and search everything your account can see. Photos zoom, video and audio stream (with seeking), text and PDFs preview. Save anything to the phone's Downloads or open it in another app. Where you may edit: upload, new folder, rename, delete.
- **Links:** make a link with an expiry, password and download limit, copy or share it, show its QR code, turn it off.
- **Sync and backup**, per folder pair:

  | Mode | What happens |
  |---|---|
  | Back up to Burrow | New and changed files go to Burrow. Deleting on the phone deletes nothing on Burrow. |
  | Keep in sync both ways | Additions, changes and deletes go both ways. |
  | Keep a copy on this phone | The Burrow folder is copied to the phone and kept up to date. |

  The phone side can be any folder: Downloads, the top of the storage, a memory card or a USB drive (with All files access on; without it, Android's own folder picker is used, and it refuses Downloads and the top of the storage). The Burrow side has to be a folder you can add to, so a library mounted read-only (see [Writable folders](#writable-folders)) works for **Keep a copy on this phone** only.

  **Photos and videos** backs up the whole camera roll, with photo locations kept, a minute or two after each new photo. Every pair also runs hourly, only on Wi-Fi or only while charging if you like. When a file changed on both sides, both versions are kept. Files deleted from Burrow wait 30 days in its trash. Large uploads resume where they stopped, and each one is checked end to end with SHA-256.
- **Share from any app.** Pick Burrow in the share menu to show a QR code that anyone can scan to download what you shared. The link works for 30 minutes and you can extend it up to a week. Web links show as their own QR code. Choose Add to folder to save to Burrow instead.
- Drag files in from another app on a foldable, in split screen or in DeX. Drop them on the folder you're in or on any folder row.
- **Drag files out** of Burrow into another app beside it. The other app reads the file straight from the NAS, with no download first. Hold any file or folder and drag it onto a folder or the path bar to move it.
- **The phone's own files:** **This phone**, plus any memory card or USB drive, sits in the place menu at the top of Files next to Burrow. The first time, Android asks you to turn on **All files access** for Burrow in its settings. Then you can browse every folder, search by name, open, send to another app, rename, move, copy and delete. Android still keeps apps' private folders (`Android/data`) to the apps themselves.
- **Pick several:** hold a file or folder to start picking, and tap to add more. The bar at the top sends, copies, moves or deletes them all. Dragging a picked item takes the others along.
- **Other connections, on the phone only:** pair with another Burrow (someone else's, with the account they made for you), add an SMB share, or add an **App folder** (a folder another app shares with Android, such as a cloud drive app's), in Settings, Connections, or from the place menu at the top of Files. Their keys and passwords are sealed in the phone's Keystore and never reach your own Burrow. Copy to and Move to work between any two places. On an unfolded phone or a tablet, the split button at the top puts a second place beside the first to drag files between them, and it is still there the next time you open the app. Dragging between places copies, and the original stays where it was. If a copy can't land, the app says why right away, and a folder Burrow can't write to shows a lock in its path bar.
- **Link to my NAS** (admins) hands a phone connection to your Burrow, so it becomes a library there for everyone you give access to. For another Burrow, the phone makes a REST-only token on it for your account, which you can delete there like any token.
- **Built for phones and foldables:** one pane at a time on a phone or a folded foldable. Unfolded or on a tablet, the list has the whole screen until you open a file, which slides in beside it. Folders open without the list going blank, a folder you have been in shows at once at the place you left it, and pulling down refreshes. Half-folded on a table, a photo or video takes the top half and the details the bottom.

### How the phone connects

- **End to end:** every request the app makes is encrypted a second time, inside HTTPS, with keys only the phone and Burrow hold. A reverse proxy (Nginx Proxy Manager included) sees one URL and scrambled bytes: no file names, paths, contents or credentials. This works with either setup above; nothing extra to configure.
- **Post-quantum:** keys come from ML-KEM-768 and X25519 together, mixed with a secret that only ever travels inside the QR code, and are renewed every hour. Requests are sealed with AES-256-GCM and each one is accepted once.
- **Nothing to steal:** no password or reusable token ever crosses the network. A server that isn't your Burrow can't complete the handshake, so the app won't talk to it, even on a Wi-Fi network that copies your home address.
- **Removal:** paired phones are listed under **Settings → Phones** (and per user under **Users**). Removing one cuts it off at once; resetting a user's password removes their phones too.
- **On the phone:** the key is sealed by the Android Keystore and excluded from backups and phone-to-phone transfers. A new phone is paired again.

### Reach from anywhere

Phones can reach Burrow away from home with no port forwarded on your router and no reverse proxy. Turn on **Settings → Reach from anywhere**. Burrow then runs a small [tethersys](https://github.com/xattribution/tethersys) bridge next to itself (it ships in the Docker image), and each paired phone joins it in the background the next time it connects.

- **The way in:** the phone connects straight to Burrow when the two networks allow it (hole punching). Otherwise it goes through a public relay that only ever sees encrypted bytes. The app tries Burrow's own addresses first and uses the bridge when they don't answer.
- **What it reaches:** only what the public port serves, which is the phone channel and share links. The channel inside is end-to-end encrypted and certificate-pinned exactly as above, so the bridge and any relay see no names, paths or contents.
- **Who gets in:** only phones paired with this Burrow. Each one gets a one-use invite through its own encrypted channel. Removing a phone, or its user, removes it from the bridge too.
- **Someone else's Burrow:** a Burrow you paired with in **Connections** is reached the same way when its admin has this turned on.
- **Faster direct paths (optional):** set `BURROW_TETHER_PORT` to a fixed UDP port and forward that one UDP port. Without it, hole punching still works on most networks.

The bridge keeps its identity in `state/tether`. The app shows how it's connected under **Settings**: at home, from outside, or over tethersys (directly or through a relay).

### Checking a download

Each release lists the APK's SHA-256 and the SHA-256 of the certificate it is signed with; every release uses the same certificate. To check by hand: `apksigner verify --print-certs burrow-v1.0.0.apk`.

### Who can change files

Burrow reads and writes your files as the account the container runs as (`user:` in the YAML, or `PUID` and `PGID` in `.env`, which the installer sets to the owner of the install). It can change whatever that account can change on the NAS itself. Admins can edit everywhere. Other users can edit the folders you give them **View and edit** on (**Users → Folder access**), which is what a new folder starts with.

Deleted files move to a hidden `.burrow-trash` folder on the same mount and are removed after 30 days.

To stop Burrow changing anything, mount the library read-only: add `LIBRARY_MODE=ro` to `.env`, or `:ro` to the `/data` line on TrueNAS. A folder mounted on top of it without `:ro` stays writable:

```yaml
volumes:
  - /mnt/pool/files:/data:ro                  # the library, read-only
  - /mnt/pool/files/Photos:/data/Photos       # writable: phone backups land here
```

## All your devices, with this Burrow as the server

One more line in the container's settings makes this Burrow your own Netspline server too:

```yaml
      BURROW_SERVE_CONNECT: https://netspline.example.com
```

Your computers and phones then sign in there with your Burrow username, password and two-factor code. The web UI at that address shows the folders of all of them beside the NAS's, and search covers those that are on. Each user has devices of their own and sees no one else's. Share links, paired phones, tokens and the LAN port stay as they are.

1. Give that name a proxy host like the one in [Option A](#option-a-proxy-host-recommended): scheme `https`, port **47824**, the same **Advanced** lines. Also turn on **Websockets Support**. Use a name of its own, not the one your share links have. A [Cloudflare tunnel](#option-c-cloudflare-tunnel) can lead both in.
2. Check that the proxy's address is in `BURROW_TRUSTED_PROXIES`. The limits on wrong passwords count visitors by it.
3. Add the line and start the container again. The browser now shows the Netspline app instead of Burrow's own page, at home and under the new name; old bookmarks lead to the same places. **Settings → Addresses** shows the name. If you still see Burrow's page, **Settings → Connect** there says why it didn't start.
4. Under **Settings**, set the home address (for example `https://192.168.1.20:47823`), so devices at home don't go through the proxy. Turn on two-factor sign-in: this address takes sign-ins from the internet.
5. On a computer, choose **Use my own server** in the app, type the address and sign in. Then open the address in any browser and approve it there. Or use a code from **Add device**.

Good to know:

- **Straight from device to device:** without anything else, files between two places outside your home go through this server. Publish UDP port **3478** (`3478:3478/udp`) and forward it, and many go straight from one side to the other. If you'd rather open nothing, an admin can name a public STUN server under **Settings → Direct connections**; it sees the public addresses of the two sides, never files or codes. `BURROW_CONNECT_STUN_ADDR: off` turns it off.
- **Signing in, one's own way:** several Google and Apple accounts on one username, an authenticator app required for everyone, passwords turned off, and a recovery email once a mail server is set up. All under **Settings**, **Signing in** and **Email**, and all off until you choose it.
- **Lost a device, or think someone has your password?** Remove a device under **Devices**. To sign out everything at once, have an admin set a new password under **Users**, or run `burrow reset-password <username>` in the container. That also ends the user's sign-ins, tokens, paired phones and open codes. Changing your own password under Settings leaves your devices signed in.
- **Asked once more:** when you signed in more than ten minutes ago, adding a device or a phone, making a token and opening MCP to the internet wait for an OK that counts once and for that call only. Changing users, sign-in or the mail server and opening the web UI to the internet ask for Google, a PIN, a code or the password, as each person chose.
- **Back up** the state folder. `burrow backup x.db` also writes `x.connect.db`, but the NAS's own keys are only in `connect/users` in the state folder. After putting an older copy back, look through **Devices**: one you removed since then can be on the list again until a device that knows better connects.
- **Another name for it:** change the line and start the container again. Devices that signed in at the old name go on there by themselves, so let it keep leading to port 47824. You sign in again in the browser, Google needs the new redirect address, and AIs have to be connected at the new address.
- **Going back to an older version** works. A version that doesn't know the line ignores it. Computers and phones that were on your account then show up as paired phones; remove the ones you don't want there.
- Whoever runs the NAS can reach the folders its users share from their computers. [docs/CONNECT.md](docs/CONNECT.md#8-a-burrow-that-is-its-own-server) says how this differs from a server run by someone else.

## Connecting Claude, ChatGPT and coding agents

A Burrow that is its own Netspline server (the section above) has one address for AIs, `https://netspline.example.com/mcp`. You add each AI once, sign in with your Burrow username, and say on the page that opens what it may do:

| | |
|---|---|
| **Files** | Your own files, in the folders you tick, on this server and your other devices. Reading and changing are ticked apart |
| **Drop-off** | A place where AIs leave files for each other or for you, deleted after 24 hours at most. It isn't part of your folders. A person can fetch something with a link and a secret |

**Settings → AIs → Add an AI** at `https://netspline.example.com` has the address, the command for Claude Code, and keys for programs that can't sign in. The first time, an admin turns it on there. A connector added earlier for `/share/mcp` goes on working and has the drop-off alone.

**Claude** (web, desktop and phone)

1. On claude.ai, open **Customize → Connectors** and add a custom connector. In a team, an owner adds it in the organization's settings.
2. Enter the address, then choose **Connect**.
3. Sign in to Netspline, check that the page says **claude.ai** asks, tick the folders, and choose **Connect**.

So that Claude can send and get larger files by itself, add `netspline.example.com` to the allowed websites under **Settings → Capabilities**. It counts for new chats.

**ChatGPT** (web)

1. Turn on **Developer mode** in the settings, under **Apps → Advanced settings**. In a workspace, an admin has to allow it.
2. Create an app there with the address and **OAuth**.
3. Sign in to Netspline, check that the page says **chatgpt.com** asks, tick the folders, and choose **Connect**.

The names of these menus change, and some plans let ChatGPT only read: it can then get files that were left for it, but not leave any.

**A coding agent**, on the computer it runs on

```bash
# Claude Code. Then type /mcp in it, choose netspline and sign in
claude mcp add --scope user --transport http netspline https://netspline.example.com/mcp

# Codex
codex mcp add netspline --url https://netspline.example.com/mcp
codex mcp login netspline
```

Other programs that take a remote MCP server with OAuth need only the address. On each further computer, choose **A new AI** on Netspline's page; going on as an earlier one signs that one out.

**A hub that connects many AIs** gets one key under **Several AIs through one program**, and can say which AIs it has and which one calls, so they are told apart and hear what was left for them. The wiki page "Several AIs through one program" says how.

**Try it.** Tell one AI "Leave plan.md for ChatGPT in the Netspline drop-off", and give the other the sentence it answers with. Nobody is notified, so the receiver has to be told. For someone who isn't connected, ask for a link.

What another AI sends can be wrong or meant to trick yours. Netspline marks it as data, but look at what your AI wants to do with it. How it all works is in [docs/CONNECT.md](docs/CONNECT.md#9-servers-for-ais-on-it).

## Connecting an LLM

Create a token in **Settings → MCP and API tokens → New token**. Burrow shows the token once, together with a ready-made client config:

```json
{
  "mcpServers": {
    "burrow": {
      "type": "http",
      "url": "https://share.example.com/mcp",
      "headers": { "Authorization": "Bearer brw_..." }
    }
  }
}
```

A token never reaches further than the account that made it, and you can narrow it further when you create it or later with **Edit**:

| Setting | Choices |
|---|---|
| Tools | Each tool **Off**, **Ask** or **On**, grouped as read, share, edit and admin, with presets: Read only, Read and share, Everything, Nothing. New tokens start at Read and share, all on Ask. |
| Folders | Every folder the account can see, or only the folders you list. Search, previews, links, the change log and edits all stay inside them, and the token sees only links that point there. |
| REST API | Off by default: the token works only at `/mcp`. On: scripts can use it too, with the same folders, and sharing or editing only if it offers a share or edit tool. |

**Ask** marks the tool so Claude Code asks you before every call, in every permission mode (auto and bypass included), with no "don't ask again". Other MCP clients may treat it like **On**, which leaves the decision to the client's own permission settings. A token without the admin tools has no admin powers, even when an admin made it. Tokens made before these settings existed offer every tool on **Ask** and keep REST API access.

Delete the token in Settings to cut access. MCP is reachable on the LAN port, and on the public port only if you turn that on under **Settings → Public port**.

### Claude Code plugin

For Claude Code, install the plugin instead of pasting the config:

```
/plugin install burrow --marketplace xattribution/netspline
```

It asks for the MCP endpoint and a token, and keeps the token in your system's credential store rather than a settings file. It also adds a hook that asks you before every Burrow call, on top of the token's **Ask** settings. Besides the tools, it adds five commands:

| Command | What it does |
|---|---|
| `/burrow:find <description>` | Finds files from a plain description |
| `/burrow:share <what> [options]` | Makes a link: "the 2024 tax folder for mom, one week, with a password" |
| `/burrow:links` | Lists your links, flags the exposed ones, turns off the ones you pick |
| `/burrow:changes [span] [folder]` | Summarizes what changed |
| `/burrow:drop <name>` | Makes an upload-only link (admins only) |

Or just ask: "find the bracket STL I changed last week and give me a link to it". See [`claude-plugin`](claude-plugin/README.md).

## Configuration

Everything you'd normally change is set in the app. Environment variables cover only the plumbing:

| Variable | Default | Purpose |
|---|---|---|
| `BURROW_ADDR` | `:47823` | LAN port: the whole app |
| `BURROW_PUBLIC_ADDR` | `:47824` | Public port: share links only (`off` to disable) |
| `BURROW_TLS_CERT`, `BURROW_TLS_KEY` | unset | Certificate and key files; without them Burrow makes a self-signed pair in `state/tls` |
| `BURROW_TLS_PQ_ONLY` | `false` | Refuse clients without hybrid post-quantum key exchange |
| `BURROW_DATA` | `/data` | Library root |
| `BURROW_DROP` | `/drop` | Writable folder for file-drop uploads |
| `BURROW_STATE` | `/state` | Database and thumbnail cache |
| `BURROW_SCAN_HOURS` | `6` | Full rescan interval; live updates cover the time between |
| `BURROW_WATCH` | `true` | Live updates through inotify |
| `BURROW_TRUSTED_PROXIES` | loopback | Proxies allowed to set `X-Forwarded-For`; add your reverse proxy's address |
| `BURROW_SERVE_CONNECT` | unset | The address at which this Burrow is also your Netspline server: [All your devices](#all-your-devices-with-this-burrow-as-the-server) |
| `BURROW_TAILSCALE_KEY` | unset | A Tailscale auth key: with `BURROW_SERVE_CONNECT`, the server joins that network by itself. Without it, an admin connects it under Settings, Tailscale |
| `BURROW_AI_SHARE_DIR` | `aishare` in the state folder | With the line above: where files wait that one AI hands to another. An empty folder outside the library |
| `BURROW_NAME` | host name, or `NAS` with the line above | What your other devices call this one |
| `BURROW_TETHER_PORT` | random | UDP port for the Reach from anywhere bridge, if you want to forward one |
| `BURROW_TETHER_BIN` | found | Path to `burrow-tether` when it isn't on the `PATH` or next to `burrow` |

Folders named `.zfs`, `@eaDir`, `#recycle`, `.Trash-*`, `$RECYCLE.BIN` and a few others are always hidden. You can edit that list under **Settings → Hidden names**.

## Security model

- **Transport:** HTTPS only, TLS 1.3 only, hybrid post-quantum key exchange preferred, HSTS. Plain HTTP is answered with a redirect or an error and nothing else.
- **Exposure:** the public port serves share links and nothing else unless you add the web UI or MCP to it.
- **Files:** Burrow changes files as the account its container runs as, so it can do what that account can do on the NAS. Writing also needs an edit grant, and a user can't move or delete a folder holding something they may not change. Mount the library with `:ro` and the kernel stops every write.
- **Phones:** end-to-end encrypted inside HTTPS with post-quantum hybrid keys (ML-KEM-768 + X25519 + the QR code's secret), AES-256-GCM, one-time message numbers; no reusable credential is ever sent. See [How the phone connects](#how-the-phone-connects).
- **Paths:** every path is checked against the enabled libraries and hidden names, must be spelled exactly as on disk (so case tricks don't work on case-insensitive datasets), and is opened without following symlinks, even one swapped in after the check.
- **Permissions:** every request runs as a user and is checked against that user's folder grants. Share links run with their owner's share permission, so a recipient never sees more than the owner could share.
- **Link ids:** 12 random characters (about 70 bits). Custom names are easier to guess, so add a password when you use one. More than 30 unknown link ids from one address in 15 minutes blocks that address for 15 minutes.
- **Guessing limits:** every attempt is counted before it's checked, so parallel guesses can't get past the limit.
  - Sign-in: 8 per 15 minutes per address and 30 per hour per account.
  - 2FA codes: 10 per 15 minutes per account.
  - Share passwords: 10 per 15 minutes per address and 50 per hour per link, from all addresses together.
- **Download limits:** each browser counts once per file, whether it previews or downloads, and can then resume or seek for 6 hours. Every other request counts, so no Range trick gets a file for free.
- **Caching:** share content is sent with `Cache-Control: private, no-store`, so neither the proxy nor the browser keeps a copy.
- **Uploads:**
  - Each file goes to a hidden temporary name, is flushed to disk, then renamed into place.
  - Uploads are refused once free space falls below a reserve (1% of the volume, between 1 and 50 GB).
  - Leftovers from a crash are cleaned up after a day.
- **Served files:** HTML and SVG are served with a sandbox policy so they can't run scripts on Burrow's address.
- **Cross-site requests:** sign-in, sign-out, setup and every change need a header a page on another site can't send.
- **First launch:** setup needs the key printed in the container log, unless the browser runs on the server itself.
- **Accounts:**
  - Two-factor sign-in with authenticator-app codes is available to every user. Turning it on needs the password, each code works once, and you get 10 single-use recovery codes.
  - API tokens can't change passwords, 2FA, tokens, settings or users.
  - Each token is narrowed to its own tools and folders on every request, MCP and REST alike: the narrowing is applied to the account it acts as, so every permission check that guards the web UI guards the token too.
  - The database (password hashes, 2FA secrets) is readable by Burrow's user only.
- **Recovery:** an admin can set a new password under **Users**, which also revokes that user's API tokens. If you lose the only admin password, run `docker exec <container> burrow reset-password <username> --admin`. It prints a temporary password, turns off that user's 2FA, revokes their tokens and makes them an admin. Links and settings are kept.

## Development

```bash
go test ./...
BURROW_DATA=./testdata BURROW_STATE=./state BURROW_DROP=./drop go run .   # then https://localhost:47823
```

The phone app is in `android/`: a Kotlin Multiplatform core (`shared`: the encrypted channel, API client and sync engine) and the Jetpack Compose app (`app`). Its tests start the Go server and talk to it for real. It builds in two editions: `burrow` for a self-hosted Burrow, and `netspline`, the consumer edition with accounts (`:app:assembleNetsplineDebug`); `android/app/build.gradle.kts` says how they differ.

```bash
cd android
./gradlew :shared:jvmTest :app:testBurrowDebugUnitTest   # protocol, sync and UI tests, with screenshots
./gradlew :app:assembleBurrowDebug                       # app/build/outputs/apk/burrow/debug/app-burrow-debug.apk
```

Reach from anywhere needs Rust. The tests that use it are skipped without these builds:

```bash
(cd tether && cargo build --release)                                            # the bridge
BURROW_TEST_TETHER_BIN=$PWD/tether/target/release/burrow-tether go test ./...
ANDROID_NDK_HOME=/path/to/ndk android/tether/build.sh                           # the app's library (cargo-ndk)
```

Pushing a `v*` tag builds the release APK, signed with the key stored in the repository's `release` environment, and attaches it to a GitHub release. CI runs on self-hosted runners for pushes and tags; [docs/CI.md](docs/CI.md) explains the setup.

## Try Netspline

This runs a Connect server that anyone on this computer can sign in to without a password, for trying things out only.

1. Start the server:
   ```bash
   BURROW_CONNECT_DEV=1 BURROW_CONNECT_DATA=./connect-data go run ./cmd/burrow-connect
   ```
2. Start the app in another terminal. It opens in your browser:
   ```bash
   BURROW_CONNECT_URL=http://127.0.0.1:47834 go run . app --open
   ```
   Without the variable, choose **Use my own server** on the first screen and type `http://127.0.0.1:47834`. That is also how the app is pointed at [your own Connect server](deploy/connect/README.md).
3. Add a second "device" on the same computer, with its own folder for keys:
   ```bash
   BURROW_CONNECT_URL=http://127.0.0.1:47834 BURROW_STATE=/tmp/netspline-two BURROW_ADDR=:47923 go run . app --open
   ```

**A NAS or server** runs the Burrow image and joins with a code from **Devices > Add device** in the app, no browser needed. Every folder mounted under `/data` is shared with your other devices:

```bash
docker run -d --name burrow --restart unless-stopped --network host --user "$(id -u):$(id -g)" -e BURROW_JOIN='BJ-...' -e BURROW_NAME='Attic NAS' -v burrow-state:/state -v /path/to/Photos:/data/Photos ghcr.io/xattribution/netspline:latest
```

`BURROW_LAN_URL=https://192.168.1.20:47823` tells other devices the address at home when the container doesn't use the host's network. Until this branch is released, build the image yourself with `docker build -t burrow .`.

The desktop app and its installers are in [`desktop/`](desktop); the `connect` workflow builds them for Windows, macOS and Linux on every pull request. They aren't signed yet, so Windows and macOS warn before opening them.

## License

[AGPL-3.0](LICENSE). Use it, change it, share it. Whoever offers a changed version to others, also over a network, shares the changes under the same license.
