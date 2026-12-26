# Settings

Most settings are in the app under **Settings**, and the [manual](../internal/help/pages/server-app.md) explains them. This page is about the ones you set on the container.

## In the container's settings

These lines go under `environment:`, and you have to start the container again after a change. The names begin with `BURROW_` because Netspline was called Burrow in its first year.

| Line | What it does | If you leave it out |
|---|---|---|
| `BURROW_SERVE_CONNECT` | The address where your devices sign in, such as `https://netspline.example.com`. See [how to get one](reach.md) | Netspline works only at home, in the browser |
| `BURROW_TRUSTED_PROXIES` | The addresses of your reverse proxy, separated by commas | Only this machine is trusted |
| `BURROW_TAILSCALE_KEY` | A Tailscale auth key, which the server uses to join your Tailscale network when it starts | You connect it under **Settings**, **Tailscale** |
| `BURROW_NAME` | The name your devices show for this server | The machine's name, or `NAS` |
| `BURROW_LAN_URL` | The address at home, such as `https://192.168.1.20:47823`, of a NAS that joined another server's account | Netspline looks for the address itself |
| `BURROW_JOIN` | A join code that adds this NAS as a device to an account on another server. It works once | The NAS joins no other server |
| `BURROW_TLS_CERT`, `BURROW_TLS_KEY` | The files of your own certificate, which are read again when they change | The server makes its own certificate |
| `BURROW_TLS_PQ_ONLY` | `true` refuses browsers without post-quantum encryption, so older browsers can't open links | `false` |
| `BURROW_SCAN_HOURS` | The hours between full scans | `6` |
| `BURROW_WATCH` | `false` stops watching for changes between scans | `true` |
| `BURROW_CONNECT_STUN_ADDR` | `off` turns off the helper for direct connections on UDP port 3478 | The helper is on |
| `BURROW_AI_SHARE_DIR` | The folder for files that AIs leave for each other. It has to be empty and outside your files | A folder in the state folder |
| `BURROW_SEND_PROGRAMS` | A folder with the programs you offer to people who send very large files | None are offered |
| `BURROW_TETHER_PORT` | A fixed UDP port for phones paired with the earlier app, in case you want to forward it | Any free port |
| `BURROW_TETHER_BIN` | The path of the program for those phones | Netspline looks for it itself |
| `BURROW_ADDR`, `BURROW_PUBLIC_ADDR` | The two ports inside the container. `off` closes the second | `:47823`, `:47824` |
| `BURROW_DATA`, `BURROW_STATE` | The folders inside the container for your files and for Netspline's own data | `/data`, `/state` |
| `BURROW_DROP` | The folder for uploads into a shared folder | `/drop` |

A Connect server without files has [its own settings](../internal/help/pages/own-connect-settings.md).

## What it may change

Netspline reads and writes your files as the user in `user:` (`PUID` and `PGID` with the install script), so it can do whatever that user can. What each person can do in Netspline is up to an admin.

If you don't want Netspline to change anything, add `:ro` after `/data`, or set `LIBRARY_MODE=ro` in `.env`. You can still allow changes in a single folder if you mount it again without `:ro`:

```yaml
volumes:
  - /mnt/tank/files:/data:ro
  - /mnt/tank/files/Photos:/data/Photos   # phones save their photos here
```

Deleted and replaced files stay in **Recently deleted** for 30 days. They are kept in a hidden folder `.burrow-trash` on the same disk.

## Folders that are left out

System folders such as `.zfs`, `@eaDir`, `#recycle`, `.Trash-*` and `$RECYCLE.BIN` don't show up. The list is under **Settings**, **Folders**.
