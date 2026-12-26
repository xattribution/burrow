---
title: Set up the self-hosted server
about: {server} is one container on your NAS or server with search, a file manager, share links, phones and AI access. Start it, make the first login, open it to the internet, update it and back it up.
for: server
words: truenas app, custom app, install via yaml, docker run, setup key, first launch, burrow setup, nginx proxy manager, reverse proxy, public port, port 47823, port 47824, certificate warning, self signed, update burrow, back up burrow, restore, downgrade, go back to an older version, verify-public, uninstall
related: burrow-connect, burrow-web, burrow-settings, burrow-users
---

{server} runs next to your files and never copies them. It's for people who have a NAS or a home server with Docker. It works alone. With [one more line](burrow-connect) it's also the server that {app} on your computers and phones signs in to.

## Get it running

**On TrueNAS:**

1. In the TrueNAS shell, run `id <username>` for the account that owns your files, and make two folders that belong to it: one for the state, one for uploads.
2. Choose **Apps**, **Discover Apps**, the three dots, **Install via YAML**.
3. Paste the file `deploy/truenas-app.yaml` from the source. Set `user:` to the numbers from step 1, and the three paths to your own. The app's name has to be lowercase.
4. Choose **Install**, and open `https://<address of the NAS>:47823`.

**On any other machine with Docker:**

```
curl -fsSL https://raw.githubusercontent.com/xattribution/netspline/main/install.sh | sudo bash -s -- install /path/to/your/files
```

{server} only speaks HTTPS and makes its own certificate at first, so the browser warns you. At home you can accept it once.

## The first launch

1. Type the **Setup key**. It's in the container's log: `docker logs burrow`, or **Logs** on the app's page in TrueNAS.
2. Choose an **Admin username** and a **Password** with at least 10 characters.
3. Type the **Public address** if you have one already, such as `https://share.example.com`. Links and QR codes use it. You can add it later.
4. Under **Folders to index and share**, take out what nobody should find. What you leave out can't be searched, opened or shared.
5. Choose **Finish setup**.

   ![The page Set up with the admin username, the password, the public address, the folders and Finish setup](web-setup)

The first scan takes seconds for thousands of files and about half a minute for a few hundred thousand.

## Open it to the internet

{server} has two ports, both HTTPS:

| Port | What it serves | Open it? |
|---|---|---|
| 47823 | Everything: the web UI, search, settings, AI access | No. Keep it at home |
| 47824 | Share links and the phone app. The web UI only if you turn it on, or under the [address for {app}](burrow-connect) | Yes, through your reverse proxy |

No proxy, or no way to open a port? [Use a Cloudflare tunnel](cloudflare-tunnel).

In Nginx Proxy Manager:

1. Add a **Proxy Host** for your name: scheme `https`, the address of the NAS, port `47824`.
2. Under **SSL**, request a certificate and turn on **Force SSL** and **HTTP/2**.
3. Copy `state/tls/burrow.crt` into the proxy's data folder, so the proxy can check that it talks to your {server}.
4. Under **Advanced**, paste:

   ```
   client_max_body_size 0;
   proxy_request_buffering off;
   proxy_read_timeout 3600s;
   proxy_ssl_verify on;
   proxy_ssl_trusted_certificate /data/burrow.crt;
   proxy_ssl_name burrow;
   proxy_ssl_server_name on;
   proxy_ssl_protocols TLSv1.3;
   ```

5. Set `BURROW_TRUSTED_PROXIES` to the proxy's address and start the container again. Without it, all visitors look like one, and the limits on wrong passwords count them together. **Settings** shows the address and the line under **Name your proxy** as soon as someone comes through a proxy that isn't named.

To check it from outside, run `docker run --rm ghcr.io/xattribution/netspline verify-public https://share.example.com`. It says what can be reached and what shouldn't be.

Phones don't need any of this: see [Reach from anywhere](burrow-settings#reach-from-anywhere).

## Update it

Everything {server} knows is in the state folder, so only the container is replaced. Links, phones, tokens and sign-ins go on working.

| How you installed it | What to do |
|---|---|
| TrueNAS | **Apps**, your app, **Update**. If there's no update shown, run `sudo docker pull ghcr.io/xattribution/netspline:latest` in the shell, then stop and start the app |
| Docker Compose | `docker compose pull && docker compose up -d` |
| The install script | the same command as above with `update` in place of `install` and the path |

The version that runs is at the bottom of **Settings**.

**To go back**, put a version in place of `latest` in the image line, such as `:1.0.0`, and start again. An older version ignores what a newer one added.

## Back it up

Copy the whole state folder while the container is stopped. That's a full backup. Or, while it runs:

```
docker exec burrow burrow backup /state/backups/burrow.db
```

On TrueNAS put `sudo docker exec $(sudo docker ps -qf name=burrow)` in front instead. The file has the settings, users, links, tokens and the log of changes. It doesn't have your files, and not everything that belongs to [your devices](burrow-connect#back-it-up). Keep it private, because password hashes are in it.

To restore, stop the container, put the file in place of `burrow.db` in the state folder, delete `burrow.db-wal` and `burrow.db-shm` next to it, and start again.

## What happens behind it

It's one program with one SQLite file. It reads the names, sizes and dates of your files into an index, watches for changes, and scans everything again every six hours. It works as the user in `user:` and can do with your files what that user can. With `:ro` at the end of the `/data` line it can't change anything.

## If something goes wrong

Look at `docker logs burrow` first.

| What you see | What to do |
|---|---|
| setup key required: it is printed in the container log | Type the key from the log. A new one is made at each start until the setup is done |
| setup key required | The same |
| already set up | Someone has finished the setup. Sign in, or [set a new password](burrow-users#when-a-password-is-lost-or-stolen) |
| No folders found. | The `/data` line in the settings doesn't lead to your files, or the user in `user:` can't read them |
| couldn't open the database …: … | The state folder has to belong to the user in `user:`, on a disk with room |
| self-signed certificate: … | It couldn't write its certificate. The same reason |
| tls certificate: … | Your own certificate or its key can't be read, or they don't belong together |
| set both BURROW_TLS_CERT and BURROW_TLS_KEY, or neither | As it says |
| not available from this network | **Admin access** in Settings only lets some networks in. See [locked out](burrow-settings#who-may-open-the-web-ui) |
