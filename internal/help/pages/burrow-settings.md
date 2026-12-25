---
title: Settings of the self-hosted server
about: Everything under Settings in the web UI, and every line you can add to the container's settings.
for: server
words: burrow settings, environment variables, container settings, compose, public address, home address, lan address, public port, reach from anywhere, tethersys, libraries, hidden names, exclude files, default expiry, upload limit, admin access, allowed networks, locked out, rescan, BURROW_TRUSTED_PROXIES, BURROW_LAN_URL, pair a phone, api tokens, mcp
related: burrow, burrow-connect, burrow-users, phone-pair, ai-access
---

Nearly everything is under **Settings** in the web UI. The first parts are for admins only. Everyone has **Phones**, **MCP and API tokens**, **Password**, **Two-factor sign-in** and **Appearance**.

## Addresses

- **Connect** shows the address your devices sign in at, or why that didn't start. It comes from [one line in the container's settings](burrow-connect#turn-it-on).
- **Public address** is what share links and QR codes begin with.
- **Home address for phones and computers** is where devices look for the NAS on your own network, such as `https://192.168.1.20:47823`. If it's empty, the addresses you used at home count, as long as {server} answers there.
- In {app} the same field is **Addresses at home and in a VPN**, with room for eight, one on each line. Devices try all of them. So a NAS can have its home address and the one in Tailscale.

## The public port

Port 47824 serves share links and the phone app. Two more things can be turned on:

- **Serve the web UI under every name, and take API tokens from the internet**, or **Also serve the web UI and its API** if your server isn't one for devices. Leave it off if you don't need it. Under the address for your devices the web UI is always there.
- **Also serve MCP (still needs an API token)**, for an AI that runs outside your home.

## Reach from anywhere

Paired phones then reach the NAS from outside without an open port on your router: directly if the two networks allow it, otherwise through a relay that only sees encrypted data. It's for the [phones you paired](phone-pair) and not for the web UI. Devices that signed in don't need it.

## Folders

- **Libraries** are the top folders inside `/data`. Only what is ticked can be found, opened or shared.
- **Hidden names** are skipped everywhere, one to a line. `*` and `?` stand for any letters.
- **Connected NAS** adds [folders of other machines](burrow-nas).

**Overview** has **Rescan now**, if a change from outside doesn't show up.

## Links

**Link defaults** has the **Default expiry (hours)** for new links and the **File drop size limit (MB per file)**. 0 means no limit.

## Who may open the web UI

**Admin access** takes addresses or ranges such as `192.168.1.0/24`. Then only they can open the web UI, also under the address for your devices. That means approving a device in the browser only works from there too. Links and devices that are signed in go on working from everywhere.

**Locked out?** Stop the container, delete the entry `admin_cidrs` from the table `settings` in `burrow.db` with any SQLite program, and start it again.

## Phones, tokens and AI

- **Phones** pairs [the {server} app](phone-pair) with a QR code. Phones that signed in to {app} are under **Devices**.
- **MCP and API tokens** lets an AI or a script work with your files. Choose the tools, whether it has to ask before each call, and the folders. With [devices](burrow-connect), a token can also read folders on your computers. The [tools](ai-tools) are the same as in {app}.

## Settings of the container

These go under `environment:`. Start the container again after a change.

| Line | What it does | If it's missing |
|---|---|---|
| `BURROW_SERVE_CONNECT` | The address at which this is also [the server for your devices](burrow-connect) | off |
| `BURROW_TRUSTED_PROXIES` | Addresses of your reverse proxy, separated by commas | only this machine |
| `BURROW_SEND_PROGRAMS` | A folder with the sending programs, for the page behind [a code](transfers) | none |
| `BURROW_NAME` | What other devices call this one | the name in **Devices**, or the machine's |
| `BURROW_TAILSCALE_KEY` | Connects the server to [your Tailscale network](tailscale#without-a-click) by itself | empty |
| `BURROW_LAN_URL` | The home address, in place of the one in Settings. Several with a space in between | empty |
| `BURROW_SCAN_HOURS` | Hours between two full scans | `6` |
| `BURROW_WATCH` | `false` turns off noticing changes at once | on |
| `BURROW_ADDR` | The port with everything | `:47823` |
| `BURROW_PUBLIC_ADDR` | The public port. `off` closes it | `:47824` |
| `BURROW_DATA` | Where your files are inside the container | `/data` |
| `BURROW_DROP` | Where uploads through links go | `/drop` |
| `BURROW_STATE` | Where {server} keeps what it knows | `/state` |
| `BURROW_TLS_CERT` | A file with your own certificate | it makes one |
| `BURROW_TLS_KEY` | The key to it | |
| `BURROW_TLS_PQ_ONLY` | `true` refuses browsers without post-quantum keys | off |
| `BURROW_JOIN` | A [join code](add-nas), to be a device on another server's account | |
| `BURROW_TETHER_PORT` | A fixed UDP port for **Reach from anywhere** that you can forward | any |
| `BURROW_TETHER_BIN` | Where the helper program for it is | found by itself |

Four more are for people who work on the program: `BURROW_TETHER_LOCAL` and `BURROW_TETHER_LOG` for that helper, `BURROW_ACME_URL` for another certificate authority, and `BURROW_DRIVE_TRACE`, which writes down what the drive on Windows does.

## If something goes wrong

| Message | What to do |
|---|---|
| public address: use the form https://share.example.com | Nothing after the name, except a port |
| at most 8 addresses | Take some out of **Addresses at home and in a VPN**. Devices try no more |
| BURROW_LAN_URL must look like https://192.168.1.20:47823 | Correct the line. The port belongs to it |
| Burrow doesn't know an address your phone can use. Set the public address, or the home address for phones, in Settings. | Set one of the two, then choose **Pair a phone** again |
| give the device a name | Type one |
| only admins can do that | Ask an admin |
| not available from this network | **Admin access** doesn't include your network. See above |
| reach from anywhere is off on this Burrow | Turn it on under **Settings** |
| the bridge is starting; try again in a minute | As it says |
| the bridge didn't answer | Turn **Reach from anywhere** off and on. The log has the reason |
| the bridge made no invite | The same |
| the bridge stopped | The same. It starts again by itself |
