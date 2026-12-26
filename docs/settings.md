# Settings

What you change in daily life is in the app, under **Settings**: folders, people, ways to sign in, email, addresses, AIs, new links. The [manual](../internal/help/pages/server-app.md) explains each part.

## In the container's settings

These lines go under `environment:`. Start the container again after a change. Their names begin with `BURROW_`, the program's name in its first year.

| Line | What it does | Without it |
|---|---|---|
| `BURROW_SERVE_CONNECT` | The address at which your devices sign in, such as `https://netspline.example.com`. [How to get one](reach.md) | Only at home, in the browser |
| `BURROW_TRUSTED_PROXIES` | Addresses of your reverse proxy, with commas between them | Only this machine |
| `BURROW_TAILSCALE_KEY` | A Tailscale auth key. The server joins that network when it starts | You connect it under **Settings**, **Tailscale** |
| `BURROW_NAME` | What your devices call this server | The machine's name, or `NAS` |
| `BURROW_LAN_URL` | Its address at home, such as `https://192.168.1.20:47823`, for a NAS that joined another server's account | It finds addresses by itself |
| `BURROW_JOIN` | A join code. It makes this NAS a device on an account at another server. Works once | |
| `BURROW_TLS_CERT`, `BURROW_TLS_KEY` | Files with a certificate of your own. Read again when they change | It makes its own |
| `BURROW_TLS_PQ_ONLY` | `true` turns away browsers without post-quantum encryption. Older ones can't open links then | `false` |
| `BURROW_SCAN_HOURS` | Hours between full scans | `6` |
| `BURROW_WATCH` | `false` stops watching for changes between scans | `true` |
| `BURROW_CONNECT_STUN_ADDR` | `off` stops the helper for direct connections on UDP port 3478 | On |
| `BURROW_AI_SHARE_DIR` | Where files wait that AIs leave for each other. An empty folder outside your files | In the state folder |
| `BURROW_SEND_PROGRAMS` | A folder with the programs offered to people who send very large files | None offered |
| `BURROW_TETHER_PORT` | A fixed UDP port for phones paired with the earlier app, if you want to forward one | Any |
| `BURROW_TETHER_BIN` | Where the program for those phones is | Found by itself |
| `BURROW_ADDR`, `BURROW_PUBLIC_ADDR` | The two ports inside the container. `off` closes the second | `:47823`, `:47824` |
| `BURROW_DATA`, `BURROW_STATE` | Your files and Netspline's own data inside the container | `/data`, `/state` |
| `BURROW_DROP` | Where uploads into a shared folder go | `/drop` |

A Connect server without files has [settings of its own](../internal/help/pages/own-connect-settings.md).

## What it may change

Netspline reads and writes as the user in `user:` (`PUID` and `PGID` with the install script). It can do what that user can do, and each person can do what an admin allows them.

To rule out changes, mount the files read-only: `:ro` after `/data`, or `LIBRARY_MODE=ro` in `.env`. A folder mounted on top without `:ro` stays writable:

```yaml
volumes:
  - /mnt/tank/files:/data:ro
  - /mnt/tank/files/Photos:/data/Photos   # phones save their photos here
```

Deleted and replaced files wait 30 days in **Recently deleted**. They are in a hidden folder `.burrow-trash` on the same disk.

## Left out by itself

Folders such as `.zfs`, `@eaDir`, `#recycle`, `.Trash-*` and `$RECYCLE.BIN` don't show up. The list is under **Settings**, **Folders**.
