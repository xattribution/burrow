# Netspline: design and contracts

The consumer edition of Burrow. Install Netspline, sign in, choose folders. Every device's folders show up as one drive on your other devices. Files go from device to device. Nothing is uploaded to us.

The name is the owner's choice for now (`docs/PRODUCT.md`). The code, the server program and the container keep the name Burrow, and the relay is called Netspline Connect where people see it.

This lives on its own branch. The self-hosted Burrow on `main` keeps working as it does, and a Burrow without an account behaves as before.

---

## 1. What the person gets

| Moment | What happens |
|---|---|
| Install | One app on Windows, Mac or Linux. One container on a NAS. One Android app |
| Sign in | Google or Apple, in the system browser. On a server of one's own: a username and password |
| Second device | Sign in there too. It shows six digits, you type them on the first device. Or scan a QR code / paste a join code |
| Choose folders | Nothing is preselected. Files stay where they are |
| Use it | A **Netspline** drive in Explorer, Finder and Files, with a folder per device. The same in the app and on the phone |
| Share | A link or QR code for anyone, with expiry, password and limits, served by the device that has the file |
| AI | A key for one AI, limited to the folders you pick, read-only unless you say otherwise |

### What we can honestly promise
1. We don't store your files, thumbnails or file names.
2. We can't read what passes through the relay. Two of your devices encrypt to each other with keys we never have.
3. We can't add a device to your account. Only a device you already have, or your recovery code, can.
4. We do see: your email (or username, on a server that takes passwords), how many devices you have and what kind, their IP addresses, when they're online, how much was relayed, and billing. Device names and home addresses are stored encrypted with a key only your devices have.
5. Files are available while their device is on. Netspline isn't a backup.
6. If you stop paying, everything on your home network keeps working. Reaching devices from outside stops.
7. An AI sees only the folders you give it. What it reads goes to that AI's company.
8. Share links: TLS ends on your device, not with us. We control the domain, so an attack by us is possible in theory, and would leave a public certificate record. Everything else in this list holds even against a hostile Connect server; this one item doesn't.

---

## 2. Parts

```
 phone ──┐                                     ┌── NAS (container, headless)
 laptop ─┼── same network, or direct (tethersys) ──┼── PC (app + drive)
         └────────── Connect relay ────────────┘
                (only sealed bytes, only if needed)
```

| Part | Where | Job |
|---|---|---|
| Trust core | `internal/account` | identities, the signed device list, approval digits, codes, request signatures |
| Connect server | `internal/broker`, `cmd/burrow-connect` | sign-in, device list storage, presence, relay, share hostnames, billing. Self-hostable |
| Node | root package, `account.go`, `peer.go`, `appapi.go` | the program that has the files. Joins the account, answers peers |
| Drive | `internal/drive` | the OS drive on top of the peer client |
| App UI | `web/app/` | the consumer UI, served by the node on loopback |
| Desktop shell | `desktop/` | window, tray, autostart, installers. Runs the node as its own process |
| Site | `internal/broker/site` | landing, sign-in, link and account pages |
| Help | `internal/help` | the wiki, at `/help` on the site and on the self-hosted server. The apps only link to their server's; the desktop's node is built with `-tags nowiki`. Its README is the guide for writers |

**One protocol.** Devices talk through the phone channel that already exists (`devchan.go`: ML-KEM-768 + X25519, AES-256-GCM, replay protection). An account adds two things: a way to set up its device key from the device list instead of a QR code (`/api/d/enroll`, section 5), and one more address to reach a device at (the relay).

---

## 3. Trust (`internal/account`)

- **Identity.** One 32-byte seed per device; Ed25519, ML-KEM-768 and X25519 keys derive from it. The id is a hash of the public keys.
- **Device list (roster).** An append-only chain of signed entries: `start`, `add`, `remove`, `invite`, `recover`, `void`. Each names the hash of the one before. An entry has exactly one spelling (the bytes Go's `json.Marshal` makes; ids, hex, base64 and known words only) and carries only the fields its kind uses, so Go and Kotlin can't read one differently. A key has one role on a list, ever. Odd curve points are refused in keys and signatures. Every device verifies the whole chain and remembers its length and head, so the server can't roll it back, swap it or fork it for a device that has seen more.
- **Managers.** Computers and phones can add and remove devices. A NAS can't, except one that is its own server (section 8).
- **Account key.** Shared by current devices only, sealed to each. Encrypts device names and addresses on the server. Replaced on every removal.
- **Approval by six digits.** Commit, challenge, reveal (`join.go`). A server in the middle has one chance in a million per attempt, and each attempt needs a person to go through an approval.
- **Join code** (`BJ-…`). The seed of a one-use invite signed into the list. Whoever has it can add one device, so no approval is needed. For NAS boxes, QR codes and AI agents that set up a machine.
- **Recovery code** (`BR-…`). The seed of the recovery key. Adds a device when all others are gone.
- **The last word is the person's.** The digits are computed over the head of the list each side sees. Only the approving device can tell that they were equal, and anything it sends passes through the server. So the approving device keeps showing the digits it accepted, and the new device asks whether it says "Approved" with these same digits. It uses no list, and shares nothing, before the answer is yes. The digits tie the answer to this attempt: "Approved" may still be on the other screen from an earlier one. An attempt that broke off after the reveal is used up; only the person starts another.
- **Codes vouch for the list.** A recovery key and an invite each sign the account, its first device and their own place in the list when they are made. Someone who holds only a code can tell the real list from one the server made up, or one that hides a removal made before the code. A removal made after it can still be hidden from someone who recovers, so a recovered device shows the list and shares nothing until the person says every device on it is theirs.
- **A removed device takes its secrets with it.** Its recovery key, if it made the current one, and all open join codes stop working. One exception: when no manager is left (the only computer signed out, a NAS stayed), the recovery code keeps working, because it is the only way back in. Devices are told when the recovery code changes. Entry times never go back, and a manager cancels expired join codes, so an old one can't be dated back.
- **Devices tell each other.** When two lists differ in length, the shorter one is brought up to date over the devices' own channel (`/api/device/roster`), so a server can't hide a removal from devices that still talk to each other. Until then nothing else goes through. A device that can't be reached for it is just not reachable; lists that contradict each other stop the two from talking, with an alert, until they agree.
- **Lost everything, no code.** Start over with a new list. No file is lost, since none were stored. Old devices notice and stop. The only device signs itself off the list when it signs out, and the next sign-in starts a new one by itself. A device that signs out offline and that no other could remove keeps its key to do so later, and nothing else: every sign-in uses a new key, and a device enters a list it began without asking only while that list is its one entry. It signs itself off no list older than the last one it saw.
- **Signatures are Ed25519.** Key exchange and sealing are hybrid post-quantum now, because recorded traffic can be attacked later. Signatures can't be attacked retroactively; the entry version (`v`) leaves room for ML-DSA.

---

## 4. Connect server API

JSON over HTTPS. Bytes are standard base64 (Go `[]byte`). Errors are `{"error":"plain sentence","code":"machine_word"}`. Unless marked, requests are signed by the device (`account.SignRequest`), and the device must be on the account's list. "Pending" means a signed-in device that isn't on the list yet may call it too.

| Call | Does |
|---|---|
| `GET /v1/config` (open) | `{name, version, links_domain, providers:["google","apple","password"] (those that are set up, and `dev` on a developer server), self_hosted, relays:[url], stun:[host:port]}`. `relays` are iroh relays for direct connections; without any, devices use the same network or `/r/`. `stun` are the servers that tell a socket its public address (section 10) |
| `GET /signin?device=<id>&challenge=<b64url S256>&redirect=<url>&state=<s>&kind=<kind>` (browser) | sign-in page; `/signin/google`, `/signin/apple` or `/signin/password` with the same query skips the choice. `kind` is shown when the person agrees. `redirect` is `http://127.0.0.1:<port>/…` or `netspline://signin` (`burrow://signin` is accepted too, for the Burrow build of the phone app). Ends with `redirect?code=…&state=…` |
| `POST /v1/signin/redeem` `{code, verifier, device:Public, kind}` (signed by `device`, unknown until now) | binds the device to the account: `{account, email, provider, devices, approve_at}`. `devices` is 0 for a new account. `approve_at` is the page where the owner can approve it, only from a server that is a NAS. The device is pending until the list has it |
| `POST /v1/signin/device` `{device:Public, kind}` (signed) | for screens without a browser: `{user_code, verify_url, poll_seconds, expires}` |
| `POST /v1/signin/device/poll` `{user_code}` (signed) | `202` while waiting, else as `redeem` |
| `GET /v1/roster?after=<n>` (pending) | `{account, entries:[Entry]}` from entry n+1 |
| `POST /v1/roster` `{account, entry}` (pending) | appends one entry. The server verifies the chain itself. `409 {"code":"behind"}` if someone else was first. An `add` signed by an invite may come from a device the server doesn't know yet: the entry itself names it |
| `GET /v1/invite?account=<a>` (signed by the invite's identity) | roster for someone holding a join code |
| `POST /v1/roster/reset` `{entry}` (pending, signed in within 10 minutes) | starts over with a new `start` entry. Refused (`still_used`) while a listed device that could approve this one was on in the last day. A list with no devices left, or none that can approve, is no obstacle |
| `GET /v1/me` | `{account, email, provider, plan, relay:{used,limit}, host, cloudflare}` where `plan` is `{state:"trial\|active\|past_due\|ended\|self_hosted", until}` `host` is this device's share hostname, and `cloudflare` says that this request came through Cloudflare. Each device in `/v1/devices` has the same about its tunnel |
| `GET /v1/devices` | `[{id, kind, online, last_seen, epoch, sealed}]` |
| `PUT /v1/presence` `{epoch, sealed}` | this device's `Presence`, sealed with the account key |
| `GET /v1/events` | server-sent events: `roster`, `joins`, `presence`, `plan`. Data is `{}`; a client refetches. A comment every 20 s |
| `POST /v1/joins` `{commit}` (pending) | asks to be approved. `{id, expires}`; ten minutes. `409` if nobody could: `no_devices`, `no_manager` |
| `GET /v1/joins` (manager) | `[{id, device:Public, kind, commit, created, ip, challenge, reveal}]` |
| `GET /v1/joins/{id}` (its device, or a manager) | the same for one |
| `POST /v1/joins/{id}/challenge` `{nonce}` (manager) | once. Fails if one is set |
| `POST /v1/joins/{id}/reveal` `{nonce}` (its device) | once, only after the challenge |
| `DELETE /v1/joins/{id}` | deny or withdraw |
| `GET /v1/tunnel` (`Upgrade: websocket`, or `burrow-tunnel/1`) | section 6 |
| `ANY /r/{device}/api/d…` (signed as `stream`) | relays to that device of the same account |
| `PUT /v1/receives` `{handles:[hex]}` | the codes for sending to this device, by handle (section 10). At most 200. Kept in memory, for as long as its tunnel is open; `409` without one |
| `GET /send/{handle}` (open) | `{online, page}`: a device is there for that code. `page` is where a browser can send to it, on its share hostname, or `""`. Else `404 {"code":"nobody"}` |
| `POST /send/{handle}/hello`, `/x` (open) | passes a sender's sealed request on to that device. `X-Burrow-Relay: 1` is on every answer |
| `POST /v1/billing/checkout`, `/portal` | `{url}` for Stripe |
| `DELETE /v1/account` (listed, signed in within 10 minutes) | deletes everything |

`email` in these answers is what to call the account: an email address, or the username of someone who signs in with a password (`provider` is `password` then).

### Usernames and passwords

For a server a person runs for themselves. On when neither Google nor Apple is set up, or with `BURROW_CONNECT_PASSWORDS=1`; never together with payments. Nobody can sign up. A key is needed for every login:

| Page (browser) | Does |
|---|---|
| `GET`, `POST /setup` | makes a login with a key. While there is no login, the key is the setup key, which the log shows at every start until it was used. It follows from the database's secret, so it isn't stored and a restart doesn't change it. After that, `burrow-connect invite` prints keys. If passwords are the only way to sign in, `/` and `/signin` lead here until the first login exists. The query of `/signin` is kept, so an app that was signing in goes on |
| `POST /signin/password` | the sign-in form. Goes on to the same consent page, app redirect, typed code or account page as Google and Apple |
| `GET`, `POST /reset` | sets a new password with a key from `burrow-connect reset-password <username>` |
| `POST /account/password` | changes the password; needs the current one |
| `POST /account/login` | adds a login to an account from Google or Apple, within 10 minutes of signing in. The account and its devices stay the same, also when Google is later turned off |

- Invitations and reset keys work once, for 24 hours, and are stored as hashes. They travel after the `#` of a link or in a form, never in a query.
- Passwords have at least 10 characters and at most 72 bytes, and are kept as bcrypt hashes, cost 12. At most two are computed at a time and 16 wait, no more than four of these for one address.
- An unknown username gets the same answer after the same time as a wrong password. Wrong tries are limited per address (10, then 2 a minute) and per username (30, then 6 a minute). One address runs out before a username does. A browser that signed in as this person before has tries of its own, so a flood from many addresses doesn't keep the owner out there.
- Right passwords count too, because each takes a third of a second of processor time to check: 20 per address, then 10 a minute, together with the wrong ones and with setting a new password. Otherwise anyone with a login could keep everyone else waiting by signing in over and over. If an address has used up its share, a browser that signed in as this person before goes on with a share of the person's own.
- A new password ends that person's other browser sessions, sign-ins under way, and devices that aren't on the list yet. Devices on the list have their own keys and stay.
- Deleting the account deletes the login. Without any login the server is at its first launch again, with a new setup key.

**What a stolen password can do.** The same as a stolen Google session. It doesn't reach files, device names or addresses, because a device needs a place on the signed list for that: another device's approval, a join code or the recovery code. It can

- show the account page: how many devices there are, their kinds, and when they were last on;
- ask to be approved, which shows a request on the owner's devices until they deny it;
- start the device list over (`/v1/roster/reset`), but only while no listed device that can approve was on in the last day (`still_used`). The owner's devices then stop and have to be added again. The thief's list has only the thief's device, and no files;
- change the password, or delete the account on the website. The owner gets a new password with `reset-password`; a deleted account starts new. `DELETE /v1/account` refuses a device that isn't on the list.

**Join codes carry the account.** The text a person copies is `BJ-…@<account id>`, plus `#<server host>` when it isn't the default server of the build that made it, also if a person chose it there.

`Presence`, sealed with label `presence`: `{name, model, version, lan:["https://192.168.1.5:47823", "https://100.64.0.5:47823"], public, pins:[…], tether (the bridge's address as JSON), host, folders, files}`.

`lan` has up to eight addresses on private networks: the home network's first, then those in a VPN. A container learns them from the addresses admins' browsers use, and offers each only while its own certificate answers there (`homeaddrs.go`).

**The server's own place in a Tailscale network** (`tailnet.go`; `tailnet_tsnet.go`, only with the build tags `tailscale,ts_omit_debug,ts_omit_peerapiserver`, which the image sets). When an admin turned it on, `lan` also has `https://100.x.y.z:47824`, a port of that machine with the server's own, pinned certificate. Its port 443 has Tailscale's certificate and is the server under its `ts.net` name: the web app, and the account API, which accepts signatures for that Host while it is on. If Tailscale on the NAS itself leads here too, only that address is given out. When Tailscale will sign the machine out (`tailends.go`) is in the view as `until`, with the machine's page there and what leads in without it; an admin's state has `tailscale_ends` from 30 days before, and each of 30, 7, 1 and 0 days is mailed once. With key expiry turned off there, Tailscale says no date and nothing is said here.

**Choosing the way** (`ways.go`; `Ways.kt` for phones). All addresses are tried at once, with the certificate pinned, so a stranger learns nothing. The home network wins if it answers within 400 ms of the first; then come Tailscale or another VPN, a direct connection through tethersys, and the relay. What an address is follows from both ends of the connection: through a VPN one also reaches private addresses. Off the home network it looks again about each minute in use, and at once when this device's own addresses change. A VPN or direct way loses to the relay only if it is clearly slower: by a request of a few hundred bytes, or, while a transfer runs, by what the transfer gets. For that, the next part of a slow one goes through the server once; nothing is sent twice. Seconds in which the way waited for whoever reads or writes, like a paused video, don't count. The way that lost is compared anew when its delay falls below half, as when a VPN finds a straight way, and otherwise every ten minutes in use. When nothing has moved for three seconds, the other end is asked whether it still takes connections. If it doesn't, all requests on that way are ended and go on over the next one. The session doesn't depend on the way.

---

## 5. Channel enrollment (`POST /api/d/enroll`)

Sets up a device key (`DK`, as in `devchan.go`) between two devices on the same list. Like pairing, with signatures in place of the QR secret.

```
request  1 ver | 16 client id | 16 server id | 8 unix ms | 32 nonce | 1184 ek | 32 x25519 | 64 sig("enroll", all before)
reply    1 ver | 16 device id | 32 nonce | 1088 ct | 32 x25519 | 64 sig("enrolled", sha256(request | reply so far)) | sealed payload
DK       chExpand(chPRK(psk = "", ss, request, reply head incl. sig), "burrow-v1 device key")
payload  serverInfo JSON, sealed with chExpand(prk, "burrow-v1 pair payload"), aad = transcript hash
```

The server looks the client up in its list (refreshing it once if unknown), checks the time is newer than the last enrollment of that client, and creates or replaces its `devices` row, bound to the account id of the client and acting as the account's owner. When a device leaves the list, its row and sessions are deleted.

`serverInfo` gains `roster: {seq, head}`. A head that conflicts with one's own list stops the connection.

---

## 6. Tunnel

A device keeps one outgoing connection open. After `101 Switching Protocols` both sides speak yamux; the Connect server opens streams, the device accepts them. Each stream starts with one JSON line:

- `{"kind":"api","from":"<device id>"}`: HTTP/1.1 requests for `/api/d…`, nothing else is served
- `{"kind":"send","from":"<sender ip>"}`: the same, for someone with a code (`/send/…`)
- `{"kind":"tls","from":"<visitor ip>"}`: a visitor's TLS connection for this device's share hostname, from the first byte

The upgrade is a WebSocket (RFC 6455, `internal/ws`): the yamux bytes go in binary messages whose borders mean nothing, without extensions or a subprotocol. The other kind, `Upgrade: burrow-tunnel/1`, has the bare bytes after the 101 and is what apps up to 0.1.1 use. The server takes both. A device asks for the WebSocket first, sends one yamux ping to see that bytes really pass, and otherwise tries the other kind at once, unless the server itself refused with a `code`. It remembers for as long as it runs which kind worked for that server. Phones have no tunnel.

A second tunnel from the same device replaces the first. Streams and bytes are limited per device and per account.

**Behind Cloudflare** (`internal/edge`, and `cloudflare_test.go` with a stand-in): only WebSockets pass, requests are at most 100 MB, an answer begins within about 100 seconds and nothing stays silent that long. The tunnel's keepalive (20 and 25 seconds) and the event stream's (20 seconds) are well below. To requests with a `Cf-Ray` header every answer that isn't public says `private` and `no-transform`. The largest piece of an upload is 64 MB. The end of an upload, which can mean copying the file on to another NAS, answers after 80 seconds with `503 {"code":"saving"}`, and the same request again waits for the result.

**Share hostnames.** `<random>.<links_domain>`. The Connect server reads the name in the TLS ClientHello (which can span several packets) and passes the connection through. The device gets its own certificate with ACME TLS-ALPN-01, which arrives through the same path. Links people get are `https://<server>/l#<host>/<id>`: that page checks the device is online, then forwards. The part after `#` never reaches the server. If the device is asleep the page says so.

---

## 7. App API (node, loopback only)

Under `/api/app/`, for the signed-in local session. `GET /api/app/state`:

```json
{ "version":"", "platform":"windows|mac|linux|nas", "online":true, "leaving":false,
  "phase":"welcome|signin|approve|check|ready|removed",
  "device":{"id":"","name":"","kind":""},
  "server":{"address":"connect.example.com","own":true,"default":true,"providers":["google"],"error":"","help":"https://connect.example.com/help"},
  "alerts":[{"about":"list|recovery|links","text":""}], "alert":"", "alert_about":"",
  "signin":{"url":"","user_code":"","error":"","declined":false},
  "approve":{"code":"482913","opened":true,"error":"","ask":"|confirm|again","waiting":"connect|device|code"},
  "account":{"email":"","provider":"google","plan":{"state":"trial","until":0},"relay":{"used":0,"limit":0},"recovery_saved":false,"recovery_exists":false,"new_code":"|used|gone","manager":true,"last_manager":false},
  "devices":[{"id":"","name":"","kind":"","manager":true,"this":true,"online":true,"last_seen":0,"link":"this|home|tailscale|vpn|direct|relay|ready|on|offline","cloudflare":false,"folders":3}],
  "joins":[{"id":"","kind":"mac","created":0,"ip":""}],
  "folders":[{"name":"Photos","path":"C:\\Users\\…","ok":true,"files":0,"bytes":0}],
  "drive":{"available":true,"on":true,"path":"","error":""} }
```

- `phase` **check**: this device got on the list with a recovery code. It serves nobody, connects to nobody and has no drive, tunnel or published address until the person has looked at `devices` and answered with `/check`. `DELETE /devices/{id}` works. The phase survives a restart and is skipped when no other device is listed.
- `approve.code` is there from the moment the digits appear, and stays during `ask:"confirm"`: the question is whether the other device says "Approved" with these same digits. `waiting` says what for: the Connect server (`error` says what is wrong; it tries again by itself), another device, or a recovery `code` because no listed device can approve. `ask:"again"` only follows an attempt whose digits nobody saw.
- `server`: the Connect server this device uses, without `https://`; empty when there is none. `own`: it isn't the one the build comes with. `default`: the build comes with one. While this device isn't on an account and the server is its `own`, `providers` says how people sign in there (`google`, `apple`, `password`, `dev`, as in `/v1/config`), or is `null` until it is known, and `error` why it isn't. `help` is the wiki on that server. The build's own server isn't asked: Google and Apple are always offered there.
- **Which server:** the account's own while on an account, else the one the person typed in, else `BURROW_CONNECT_URL`, else the build's default (`-X main.connectURL`). What was typed is kept in `account.json` and survives a restart, a canceled sign-in, signing out and being removed. A join code that names a server uses that one and changes nothing here; one that names none means the build's default. Keys kept for `leaving` go only to the server they were made for.
- `leaving`: this device left an account while the Connect server couldn't be reached, and no device that stays could take it off the list. It keeps that key for this alone and tries in the background, also after a restart. Until it got through (or a day has passed), another device gets in only with the recovery code, so the welcome screen says to keep Netspline open.
- `signin.declined`: the approval ended after the digits were up, so the other device may have listed this one. `error` says to look there first. Signing in again makes a new key.
- `account.new_code`: time to make another recovery code, because this one was `used` here or its maker is `gone` from the list. `last_manager`: nobody could approve a device after this one signs out.
- `alerts` are independent of each other. `list` goes when the lists agree again, `recovery` when a new code is saved, `links` with `DELETE /notice`. `alert` is the first of them.

| Call | Does |
|---|---|
| `GET /api/app/events` | SSE; `state` when something changed |
| `POST /api/app/signin` / `DELETE` | start or cancel; opens the system browser, state carries the URL too |
| `PUT /api/app/server` `{address}` | use this server, typed by the person and never taken from a link: `host`, `host:port` or `https://host[:port]`; plain http only for this computer. It is kept after `GET <server>/v1/config` answered like a Connect server (8 seconds, 64 KB, no redirects, nothing about this device is sent). `400` with what to do otherwise, on an account, or while signing in |
| `DELETE /api/app/server` | back to the build's default; `400` if it has none |
| `POST /api/app/join` `{code}`, `/recover` `{code}`, `/startover` | the other ways in |
| `POST /api/app/approval` `{answer:"yes\|no\|again"}` | on the new device: did the other one say "Approved" with these digits; or ask once more |
| `POST /api/app/joins/{id}/open`, `/approve` `{code}`, `DELETE /api/app/joins/{id}` | approve or deny a new device. Opening it makes the digits appear there |
| `POST /api/app/check` `{devices:[id]}` | after a recovery: these are all mine. The ids are the other devices the person was shown; `409` if the list is different by now |
| `DELETE /api/app/notice` | the notice about links was read |
| `POST /api/app/invites` `{hours}` | `{code, expires, qr}` (`qr` is a data URL) |
| `PATCH /api/app/device` `{name}`, `DELETE /api/app/devices/{id}` | |
| `POST /api/app/recovery` | makes a new recovery code: `{code}`. `POST /api/app/recovery/saved` |
| `GET /api/app/browse?path=` | `{path, parent, places:[{name,path}], dirs:[{name,path}]}` for choosing a folder. With `files=1` also `files:[{name,path,size}]`, for choosing what to send |
| `POST /api/app/folders` `{path}`, `DELETE /api/app/folders/{name}` | share or stop sharing a folder |
| `POST /api/app/drive` `{on}`, `GET /api/app/drive/outbox`, `POST /api/app/drive/outbox/{id}` `{action:"retry\|save\|discard"}` | the drive, and edits other devices don't have yet |
| `/api/app/autostart`, `/open`, `/save`, `/show` | what a page in the desktop window can't do itself |
| `/api/tokens…`, `/mcp` | AI keys: `scope.devices` names folders on other devices, `scope.none_here` means none on this one, `expires_hours`; `GET /api/tokens/{id}/activity` |
| `GET /api/app/search?q=` | all devices at once: `{results:[{device, …Entry}], missing:[id]}` |
| `GET /api/app/receives`, `/api/app/sends`, … | Receive files and Send files, section 10 |
| `POST /api/app/signout` `{last_manager}` | takes this device off the account. `409 {"code":"last_manager"}` when no device that stays can approve others, unless `last_manager` is true: the person was told that only the recovery code gets back in. `note`: something to tell the person, when another device has to remove this one from the list |
| `ANY /api/peer/{device}/api/…` | any phone-channel call (`deviceRoutes` in `api.go`: ls, raw, thumb, search, shares, uploads, fs, trash…) on any device, this one included |

**Large files through the drive.** A send that breaks off (an error, sleep, a restart of either side, another route) leaves what arrived on the other device, and the outbox goes on from there: the item's JSON file holds the upload's id, the offset and the SHA-256 state (`Note`, see `drive.Source`). The other device is always asked how far it got, since it counts. At the end both compare the SHA-256; a file that arrived damaged is sent again. A conflict found at the end only changes the name the same bytes are stored under. The edit leaves the outbox once the other device has confirmed it. When an edit changes or is thrown away, the part over there is deleted.

**The phone's outbox.** The phone app keeps the same promises for what other apps change through the system picker, or share to a device: the file lies in the app's own storage under a fixed name (never one that came from elsewhere), waits as long as the device is away, goes only over the version it was made from, and otherwise becomes "report (from Phone).docx" next to it. Until it has arrived, the phone itself reads the new version. Settings lists what waits or failed, with Try again, Save to phone and Discard. What an app left half written is never taken for the newest version: it stays in Settings, and sending it makes a separate copy. What waits for a paired Burrow is sent to that one only, not to another one the phone is paired with later.

**Names a phone can't use.** A file whose name holds a backslash, say, is not shown on the phone, but it is never treated as missing: the folder says how many there are, a folder that holds one can be copied but not moved away, and folder sync leaves it alone on both sides and says so. A folder deleted or renamed on the phone stays on the other device while it holds hidden files or names the phone can't use.

**What the phone app may see.** Asked for once, right after signing in, with one tap: Android's windows for photos and notifications, then its page for all files (there is no window for that one; the app opens its own entry there and comes back when the switch is on). After a no, only what needs it asks again.

**When a backup runs.** `pair.runs` in the app's database: empty is what its kind did before (photos: after a new one, and hourly; other folders: hourly), `hour`, `day` (at `pair.at` minutes after midnight) or `wifi`. All of it is WorkManager's, so it survives restarts and waits for Doze. The day's time is worked out from when it was last tried, so a start of the app never puts off a run that is due. Android never tells an app that isn't running that Wi-Fi went, so for `wifi` one job is due an hour after its last look and then waits for Wi-Fi; it compares the number Android gives the connection with the last one it saw, and sends nothing.

**A server of one's own, on the phone.** The first screen has Use my own server: an address the person types, never one from a link. The app asks `GET /v1/config` there (ten seconds, 64 KB, no redirects) and keeps the address only if a Connect server answers. The ways to sign in are asked for again while the first screen is open, so one added later shows up. The choice lies next to the account's files and outlasts canceling and signing out. It can't change on an account or while signing in. A join code names its server unless it is the one the build has, and a code without a server means that one, whatever was chosen here.

---

## 8. A Burrow that is its own server

With `BURROW_SERVE_CONNECT` the Connect server runs inside Burrow (`connecthost.go`, `internal/broker/host.go`), on the public port and under a name of its own. The Host header decides: that name gets the server and the web UI, every other name what it got before. When the line changes to another name, the names it had stay good for `/v1/` and `/r/` and nothing else (`formerNames`): a device's signature names the server it signed in at, and an app opening `/signin` there is sent to the new name. Burrow signs people in. Each user is one account, and the NAS is the first device on it and a manager.

The browser gets the app, `web/app`, the same one as on a computer (`appweb.go`); its calls are in `web/test/_API.md`. Where another device's links or files are asked for, this server passes the call on as that account's device (`peerFileCall` lists what).

Direct connections need someone who tells a device its public address. That is UDP port 3478 of this server (`BURROW_CONNECT_STUN_ADDR`), a helper elsewhere (`BURROW_CONNECT_STUN`), or nobody: Settings, Direct connections. No helper is used unless an admin names one.

**What stays true.** Every entry is signed, devices check the whole list, nobody rolls it back unseen, and traffic between two devices is sealed on the way.

**What is different.** The server is a member. The promises "we can't add a device" and "we can't read what passes" are about a server run by someone else.

- Whoever controls the NAS, or has its state folder, can add a device to any user's account and reach what that person shares from their computers.
- An admin has no button for that, but can reset a user's password and sign in as them.
- A stolen web password opens the NAS from the internet and can let devices in.
- Google and Apple (`signinwith.go`) only stand in for the password. An identity `(iss, sub)` belongs to one user, who can have several, by linking while signed in or by an admin's invitation; an email address decides nothing and nobody is made a user by signing in. A user with two-factor sign-in is still asked for the code, unless they chose to trust that provider, because its own second step can't be seen. A session that came from a provider counts as old for what is asked once more (below) unless its `auth_time` is recent or a code was typed. Rows are tied to the password hash, so a reset under an older version, which doesn't know them, ends them too. A flow with `done` and `stop` set isn't about a user: whoever started it gets the identity and answers.
- What everyone has to do (`signinrules.go`, `PUT /api/signin/rules`): with an authenticator app required, a session of someone who has none opens nothing. `sessionUser` says nobody is there, `sessionOf` says who it is, and only `/api/2fa/start` and `/enable` take it, within 10 minutes of signing in. `sessions.way` is the provider a session began with, for the choice that providers count. Turning a password off empties `users.pw_hash`, which every version takes as "no password opens this"; it goes by way of the provider (`for: no-password`, `no-passwords`), which proves that the way that is left works.
- Mail (`mail.go`): one SMTP server, sealed in the settings like the providers' secrets. `mailer.send` says what went wrong, `mailer.soon` sends in the background where an answer mustn't show that a mail went out, and `mailCodes` are the six digits. The recovery address and the mailed link (`recovery.go`) are tied to the password hash like the identities. `POST /api/signin/forgot` answers before it looks anyone up.

**Signing in.** The Connect name has a session cookie only that name can set. Wrong tries are counted apart for:

| From | Wrong passwords | Codes in 15 minutes |
|---|---|---|
| the internet; a home address through the proxy; the LAN port (each for itself) | 8 in 15 minutes per address, 30 an hour per username | 10 |
| browsers that signed in as this user before | 8 in 15 minutes per browser, 60 an hour for all of them | 20 for all of them |

A browser is a stranger again after the password or the two-factor sign-in changed. Strangers who know a username can use up the tries of the first row and so keep the owner from signing in with a new browser from outside. What still works then: a browser that signed in before, the home network, and a join code from **Add device**.

**Asked once more** (`asking.go`). What outlasts a session is asked for when the sign-in is older than ten minutes. The calls are in two groups, and in doubt a call is in the second.

- `okay`, for everyday things: letting a device in, a code for one, pairing a phone, an AI's key and what it may do, turning the servers for AIs on, AI keys from outside, Tailscale. The call is answered with a question, `403 {code: "ok", ok, title, text}`, and made again with the header `X-Burrow-OK`. That counts once, for five minutes, for the same session, method, address and content. The consent page for AIs is such a question itself and is answered once.
- `sure`, for what could lock someone out or hand everything over: people, passwords, the authenticator, linked accounts, the recovery email, the providers' keys, the rules for everyone, the mail server, this app under every address, and how one is asked. It is asked in the way each person chose (`asking`, `PUT /api/signin/asking`): `provider`, `password`, `code`, `pin`, or `ok`, which is the question above. What they sign in with counts beside a PIN. Proof makes the session count as new for ten minutes; an OK doesn't.

Both want a browser's session, the header `X-Burrow` and, where the browser says where a call comes from (`Sec-Fetch-Site`, else `Origin`), this server's own page. So neither another site, one under the same domain included, nor an AI with a key can answer. A PIN is a bcrypt hash tied to the password hash like the identities, has five tries that are counted before they are looked at, and is taken nowhere but at `/api/app/confirm`. Google and Apple count with the click: they aren't made to say when they last asked for their own password, because Google does that for few apps. Whoever shares a browser that is signed in there chooses something else. An admin's `asking` in the rules is the least for people who aren't admins; admins could change it anyway.

**A password reset** by an admin or the command ends everything the old password began. Until the list is changed, the server refuses every device but the NAS (`signed_out`), and the NAS serves none. The NAS has room and turns of its own for list changes, so no device can keep it from removing one. If the list can't be changed or was filled up, the account begins again with an empty one.

**Older copies.** The NAS has its own copy of each list, and gives the server what an older `connect.db` lacks. If the whole state folder is an older one, another device's longer list does the same. Neither can take the NAS off its account.

**Copying between devices** (`peerside.go`). The web UI can copy a file or folder between the NAS and another device, or between two others. The NAS does the work as a job of that person's account, so the page can be closed, nobody else sees it, and it ends when the person is turned off or deleted. On the NAS side the person's folder access counts and is read again as it runs; the other device decides for itself what the NAS may do there. It never moves, and a taken name is refused.

- A device that goes away is waited for, up to a week. Reading goes on at the byte where it stopped. Sending goes on after the last byte that arrived; the part waits as an unfinished upload.
- Copied into a folder that is there already, with `more`, only what is missing goes, and nothing is replaced. So a copy that ended early can be started again.
- The room for all of it is checked before the first file and held.
- A file that changed meanwhile is copied again from the start, so no file is half old and half new.
- A file that can't be copied, say because Windows doesn't allow its name, is left out and named; the rest goes on. A full disk ends the copy.
- A restart of the NAS doesn't end a copy. The table `copies` holds what is under way and how far the file being copied got, with the state of its SHA-256; files that are there already are skipped. Jobs that ended are only kept in memory.
- A device gets the SHA-256 of what was read with the end of each file, and puts the file in place only if it stored the same. A file that comes to the NAS isn't hashed again by the device it is on: the channel authenticates every segment, and size, date and position are checked at each connection.
- Files between two other devices pass through the NAS, which can read them.
- The server's limit on relayed requests doesn't count the NAS's own, or a folder of thousands of files would run into it.

**Codes of errors** beyond section 4: `turned_off` (the user is turned off), `signed_out` (see above), `not_ready` (the NAS is still setting up the account), `own_device` (the NAS stays on its account), `admin_only` (deleting an account is done under Users on the NAS), `roster_full`. The web UI's calls are in `web/test/_API.md`.

---

## 9. Servers for AIs on it

One remote MCP server on the Connect name, `/mcp`, off until an admin turns it on (`aioauth.go`, `aiclient.go`, `aimcp.go`, `aidrop.go`). An AI is added once and has two abilities that are switched apart: **Files**, the library as far as the person allows, and the **drop-off** (`aishare.go`, `aibytes.go`, `aitools.go`), for handing files from one AI to another, or to a person. The drop-off is a transfer, not storage, and sees nothing of the library. `/share/mcp` has the drop-off alone, for those who were connected there; in the code and the database it is still called share.

**What it may do** is the row in `tokens` (`TokenScope`): folders to read, `change` for the ones in which it may also change files (null: all of them), the same for other devices, `dropoff`, `hub`. It is looked up at every call. Tools that change files in some folders only are kept apart in the database (`held`), so an older version finds none instead of allowing them everywhere. For the drop-off an AI is an agent in `ai_agents`: through its connection, or through its key (`client` is `key:<token>`). The person's switch for one ability never touches the other. Copies from the files to the drop-off (`share_with_agents`) need both, except for a key that had that tool before the two were one. An AI without a folder on this device (`none_here`) finds none of its links either.

**The tools come in two groups**, by title, description and, for the drop-off, name: `dropoff_…`. `/share/mcp` keeps the first names. Texts for a model name a tool through `callName`, and `spell` puts in the name that reader knows. The instructions say what each group is for and isn't for, what this AI has, and what to do about a no. Instructions and tools are put together in `aiwords.go` from what the client really has: `when` keeps a part for those that have a tool, `slot` puts in the real limit or the usual lifetime of a link. So a new text that names a tool belongs in `when`; `TestAIReadsOnlyOfWhatItHas` finds one that doesn't. `dropoff_get` isn't marked read-only, because getting can end what was for one agent alone.

**Several AIs behind one key** (`aihub.go`). With `hub` in the scope a call may name its AI: `_meta.agent` with the hub's own ID and a name, then `_meta["netspline/agent"]`, the header `Netspline-Agent` and the input `as`, which have only a name. Each is an agent of its own, `key:<token>/ <ID>` or `key:<token>/<name>` in `client` (no name begins with a space), 60 at most. All agents of a key count together against every limit (`kin`), the key's own state and scope come first, and the name ends with the hub's, so none can pass for an agent that signed in. A call without a name is the key's own, and where that could look like "nothing for you" the answer says so. Between its own AIs the hub is believed: whoever has the key has all of them.

**A hub and this server know each other's AIs.** `initialize` with a hub's key answers `capabilities.experimental.agents`, so that no other server is told of anyone. The hub then sends `agents/sync` with everyone who may use the connection. New ones are there before they call, renamed ones are renamed, and those missing are `gone`: a state beside `state`, so that the person's no outlives any list. What waits for one that is gone ends in its time, its addresses for files end at once, and it is the same agent when it is back, by list or by call. An agent known by name is taken over by the first ID that comes with that name; if two have it, by neither, because what waits for it could reach the wrong one. `hub_name` is what the hub said last, so a name the person gave stays until the hub's changes. The answer has what waits for the hub's AIs (`waiting`), and a call that leaves something for them has it in `_meta.waiting`, so the hub can tell them; the sender is told whom it still has to tell itself. An empty list is refused: it is a mistake more often than a wish. 240 agents of a key are kept with those that are gone, and those for 90 days, except the ones turned off. The wiki's page `ai-hub` has the protocol for whoever builds a hub.

**Changing files on another device** (`aichange.go`) needs three yeses: the folder in the scope, checked where the AI is connected; the person's switch on the other device, off at first; and that device's own rules when it does the work, with Recently deleted and no overwriting without the version before. It has an address of its own, so an older version refuses, and a browser can only ask there whether it is on.

**Signing in** is OAuth 2.1 as the MCP specification of 2026-07-28 asks: one authorization server, two resources, tokens that count at one address only, PKCE, Client ID Metadata Documents, and dynamic registration that stores nothing (the client ID is the registration, signed). A client that only registered says any name it likes, so the page shows the host that gets the answer, in plain ASCII letters only, and the client is recognized by name and host together. An earlier agent or its folders are never chosen for it beforehand. Documents are fetched only for people who are signed in, over https, from public addresses only, without redirects. The person signs in on the web UI's page and then sees `web/aiconsent.html`. Tokens are kept as hashes, access for an hour. A refresh token is retired when its successor is first used; used again more than a minute after that, it is a copy, and the connection ends. When a refresh token comes again after that minute, successors it had before are retired too, so a copy that keeps quiet gives itself away. A new password also ends a connection somebody has agreed to but the client hasn't fetched. A connection at `/mcp` is also a row in `tokens` whose hash no key can have, so folders, tools and activity work as for every token. Keys work at `/mcp` with their own switch, and never at `/share/mcp`. The page is built from the app's own files (`web/app/access.js`), so what an AI may do looks the same there, for a new key and later.

**A share lasts a day at most.** An agent can't get more, whatever it asks: 1 hour is the default for a named agent, 24 with a link. Only the person extends one, by a day at most each time, in the web UI or from a device of the account (`PATCH /api/ai/shares/{id}`; no token can). An agent may ask, once until it was answered. A share for one agent ends five minutes after that agent has all of it, unless the sender says otherwise; the five minutes are for answers that got lost. What ends is deleted from the disk at once. An unfinished share ends after an hour in which nothing arrived. Ending a connection at `/mcp` ends what it shared from the library; what else its agent left stays unless the owner removes the agent.

**Limits** hold for one share, one agent and all together. When there are several users, the agents of one get half of the space at most. An agent makes 200 shares with 2,000 files a day at most, and the log keeps 2,000 lines of each kind for each agent, so none can push out what the others did.

**Two locks.** What is for agents opens only through their own connection, and there is no address for it that anyone could try. What has a link opens with a secret of 99 bits, shown once and stored as a hash, in a header or in the page's field, never in the address. Addresses for sending and getting are signed, for one file and one connection, and short-lived. Names of files go into commands that machines run, so only letters, digits and a few signs survive in them (`aiName`). Downloads go into a folder of their own (`netspline-<share>/`), so a sender can't replace a file of the receiver's project by its name. Turning links off closes the existing ones; turning them on again opens those whose time isn't up.

**Between users** nothing crosses. An admin sees of others' agents the name, the last use and how much, no titles or notes. The admin network list guards the web UI and the consent page, not what AIs call, because hosted ones come from their company's network.

**Behind Cloudflare** each request stays below 100 MB: larger files go in parts of 64 MiB with the loop the tools print. Its blocking of bots and AI crawlers has to leave `/mcp`, `/share/mcp`, `/oauth/`, `/x/` and `/.well-known/` alone.

---

## 10. Sending to someone with a code

For a person without an account who has a lot to send. The owner of a device makes a code for one of its folders. The sender opens the link and gets a small program from it, with a window (`desktop/send`) or for a terminal (`cmd/burrow-send`), or sends from the browser, or uses the app.

**The code** is `BS-` and 24 characters: a 14-byte secret and a checksum, then `@server` unless it is the build's Connect server. The link is `https://<server>/send#<code>`; what follows the `#` never reaches a server. From the secret follow a **handle** (all the Connect server learns, and it can't get the code from it) and a **key**. Both ends prove to each other that they hold the key in the channel's `hello`, so whoever is in between can pass bytes on or not, and nothing else. The secret is made from a public key (the start of its SHA-256) whose private half stays on the device, and the device signs each `hello`, so someone else who was given the same code can't receive in its place either. The Connect server also remembers which device named a handle first, for 90 days after it last did, and leads it nowhere else while that device is off. A device without an account puts its own address in the code and answers the same requests there.

**What a code allows:** adding files to that one folder, and asking whether one's own files arrived. No list, no reading, no overwriting (a taken name gets a number, a folder never merges into one that was there before), no name that leads out of the folder, and nothing about what someone else sends with the same code: each file carries a key only its sender knows, so two of the same name both arrive. Names that would hide what a file is or act by themselves are changed (`.bashrc` at the top becomes `_.bashrc`, also `autorun.inf` and `desktop.ini`), and on Windows and a Mac the files are marked as coming from the internet. The size limit counts a file as at least 4 KB. Whoever holds one also learns the folder's label and note and the device's own network addresses, which the shortcuts below need. It ends by itself, a week after it was made unless told otherwise, and at once when it is turned off, in the middle of a file too.

**How the bytes go.** The transfer starts through the server in the code at once. Meanwhile the program looks for something shorter, and moves over without a break:

1. the device's own addresses, from inside the channel, on the same network or over IPv6 (`home`, `direct`). The certificate has to be the pinned one before anything is sent;
2. a connection between the two routers (`direct`, `internal/direct`): both ask a STUN server how their UDP socket looks from outside, swap that over the channel, send to each other at once, and run QUIC on it with a pinned certificate. It works when both routers give a socket the same port whoever it talks to, as most home routers do. If one picks another port for every destination (many companies, some mobile networks), it only works when the other side's router is lax, and without UDP not at all. Those stay with 3;
3. the server (`relay`). It counts as the receiving account's traffic: its monthly limit and the speed after that, its plan, and the places for visitors of share links. Nobody uses the server on their own account this way. The server asks the device whether it knows the session before it passes a request's body on, answers by itself for a code that the device said has ended, and lets one address have only so many requests refused, so junk costs the account next to nothing.

When a shortcut breaks, the next request goes through the server again, and the program looks anew.

**Going on.** Files wait in the folder under a hidden name. The device writes down which 2 MB pieces are on its disk, so a sender that lost the connection, slept or started over asks and goes on, for a week, as long as it is the same program or browser on the same computer. Each piece has its SHA-256 besides the channel's own check. A file that changes while it is being sent never arrives as a mix: the program notices, and sends the new version. It also looks at the time the system itself keeps for every change (not on FAT disks, and not in a browser). When only that is new, the pieces from before are read again and compared by their sums, and only those that differ are sent again. A file that arrived whole is known by its name, size and time. At the end the sender asks about every file once more, and says it is done only when all of them are there. Small files go many to a request. The program begins with 8 streams and adds more, up to 48, while that makes it faster.

**For the screens.** On any device through `/api/peer/{device}/…`, on a self-hosted server under `/api/…`:

| Call | Does |
|---|---|
| `POST /api/shares` `{mode:"receive", path, label, note, expires_hours, max_bytes}` | makes a code for a folder of the library: a share with `code`, `url`, `reach`, and later `received`, `received_bytes`. `path` must be in a shared folder; share it first (`POST /api/app/folders`). `reach`: `connect` (from anywhere), `address` (at the address in the code), `offline` (the Connect server doesn't lead here right now), `old` (it is too old for codes) |
| `PATCH /api/shares/{id}` `{revoked, label, note, expires_hours, max_bytes}`, `DELETE /api/shares/{id}` | turns it off, changes or forgets it. What arrived stays; deleting removes unfinished files |
| `GET /api/shares/{id}/qr.png?size=` | the link as a QR code |
| `GET /api/receives` | `{receives:[Share + {transfers:[…]}]}`, newest first. Ask every two seconds while it is on screen |
| `POST /api/receives/{id}/transfers/{t}` `{action:"pause\|resume\|stop\|forget"}` | the owner's buttons; answers with the transfer. A stopped sender may only go on after `resume`. That holds for this transfer: someone who has the code can begin another, so turning the code off is what keeps them out |
| `GET /api/app/receives` | the same of all devices: `{receives:[{device, …}], missing:[id]}` |
| `POST /api/app/show` `{receive:"<share id>", name:"<one of saved>"}` | Show in folder, on this device |

A transfer: `{id, who, state, files, bytes, files_done, bytes_done, failed, speed, left, link, started, updated, saved:[name]}`. `state`: `looking` (listing files), `sending`, `waiting` (nothing heard from the sender for 15 seconds; it may come back), `paused`, `stopped` (by the owner), `left` (the sender stopped), `done`. `left` is in seconds, `link` is `home`, `direct` or `relay`, and both are empty when nothing moves. `saved` are names in the code's folder, up to 50. `event: state` on `/api/app/events` comes when a transfer on this device begins, ends or changes state, also for the notice that it is done.

| Call (app only) | Does |
|---|---|
| `POST /api/app/sends` `{code, paths:[absolute path], who}` | sends, with a code or link. `who` is what the other side sees; empty is this device's name. `400` with a sentence for a bad code or path, `409` if the same is under way |
| `GET /api/app/sends` | `{sends:[{id, names, count, who, began, ended, phase, to, note, files, bytes, files_done, bytes_done, before, speed, left, link, paused, waiting, failed:[{path, why}], failed_count, error}]}`, newest first. `phase`: `connecting`, `looking`, `sending`, `done`, `stopped`. `paused`: `here`, `there` or empty. `waiting` is a sentence when nothing moves. `before`: bytes that were there from an earlier try |
| `POST /api/app/sends/{id}` `{action:"pause\|resume\|stop\|retry\|forget"}` | `409` when it doesn't fit. `retry` goes on where it stopped. What isn't finished goes on by itself after a restart of the app |

**The page behind the link** (`internal/sendpage`, at `/send` on the Connect server and on the device) offers the programs in the folder `BURROW_CONNECT_PROGRAMS` names (`BURROW_SEND_PROGRAMS` on a self-hosted device), from `/send/get/<file>`. The Connect server's image brings its own. For Windows the page puts the code into the name of the download, in the browser, so the window knows it when it opens. It takes the code from the `#`, works out the handle, the first 16 bytes in hex of SHA-256(`burrow-v1 receive handle` + the 14 bytes), and asks `GET /send/{handle}`. `page` is where it can go on in the browser, `""` on the device itself means here. There it calls `/send/{handle}/check`, and `/beat` first, then `/open`, `/put` and `/pack` as in `internal/receive`, without the channel but with `X-Burrow-Code`: base64url of SHA-256(`burrow-v1 receive page` + the 14 bytes). TLS ends on the device; section 1, item 8 applies. With that header the status on the device also has `name`, `note`, `left` and `ends`. Without a links domain on the Connect server a browser can't reach the device, and the page only offers the programs.

**The program from a terminal:** `netspline-send [--as "Name"] CODE PATH…`. Exit code 0: all sent and checked; 2: all but the files it lists; 1: stopped, start it again with the same files. Without arguments it asks, and offers to go on with what wasn't finished. `desktop/package/send.sh` builds it for all systems.

**The one with a window** (Windows, Mac) is the same underneath. It asks before it closes while something is sent, and offers to go on the next time. It draws with the system's own web view; on a Windows without WebView2 it opens a console and asks there. `send-mac.sh` packages it on a Mac.

---

## 11. Links to what is on another device

`carry.go`, `carrykeep.go`. A server of one's own has an address people can open anywhere, and computers and phones mostly don't. So a link to something on any device of the account can be made on the server: `https://<server>/s/<name>`. The visitor talks to the server only. While someone reads, the server asks the device for the bytes and passes them on. It stores none of them, unless the owner asks for a copy.

**What a link holds.** A row in the server's `shares`, like every link there, with two more facts: `device`, the id of the device in the owner's account, and `keep`. `path` is the path on that device. Neither can be changed later. In the database the two are one, `@<device>/<path>`, which is no path on the server. Everything else (end, password, download limit, certain people, message, address, off, visits) is the server's own and works without asking the device.

**Who asks whom.** The server is a device on the account and asks as one, over the channel of section 5 and the way that `ways.go` finds. One family of calls answers, on the device:

| Call | Answers |
|---|---|
| `GET /api/link/page?path=&p=` | `{entry, entries}`: what `path`, or `p` inside it, is, and what is in it, or beside it if it is a file |
| `GET /api/link/raw?path=&p=` | the file, with ranges. Also `/thumb`, and `/zip` for a folder |

They run the same code as a link on the device itself (`shareTarget`), so the two can't differ in what they let through. A file that breaks off goes on at the byte where it stopped, over another way if need be (`wayBody`).

**What each side checks.**

- Making one: the server looks the device up in the account of whoever asks, and asks the device whether that person may share the path. No AI and no key can make one, see it in a list, in the log of visits or in a number, change or end it, or put a file into its copy.
- Each visit, the server: the link's own rules; the owner may still use the server; the device is still on the owner's list. A removed device never comes back under the same id, so its links end.
- Each request, the device: the folder is shared right now, the link's owner may share it, `p` stays inside `path`, nothing excluded, no symlink. The device has the last word, and the server never answers from memory.
- The answer is content, not part of a page: the server takes length, range and date from it, and sets type, name and policy itself.
- Because the stored path is none of the server's, whatever looks links up by path there (the mark in a folder, renaming, the folders of a key) never takes one for a link to its own files, and an older version of the server opens it for nobody.

**What a stranger can learn.** With the link: the names, sizes and dates in it, as on any link. Not the device's name, kind, address, path or error. When the device is off: that it isn't available right now. Without the link: nothing.

**The device is off.** The page says that it isn't available right now, asks again every 15 seconds while it is on screen, and opens by itself. The owner sees "Waits for" and the device in the list of links.

**A copy on the server** (`keep`). It is made by a copy as in section 8 (`peerside.go`), with `link` in the place of the device it goes to. So it waits for a device that went away, goes on after a restart, and shows under Transfers. It lies in `kept/<link>` in the state folder.

- Before a file is sent, the server looks for one of the same size that it has already and that the owner may share. If the SHA-256 is the same too, the link uses that one, and nothing is sent. The table `kept` says which. When that file is changed, replaced, moved or deleted, it is fetched again, also when another one with its size and date takes its place.
- Once the copy is whole, visitors get the copy. At a visit, at most once a minute, the server asks the device first whether the link may still show what is asked for (it has four seconds), and then compares the two: what is new comes, what is gone goes. While it isn't whole, a visitor gets the files that are there when the device is off, but no zip. If the device says that it doesn't share this any more, the link stops, copy or not. While the device is off, its last answer counts.
- Deleting the link or its end deletes the copy, and never a file the library had. Turning a link off deletes it within the hour; turned on again, it is copied anew.
- The copy's folder has the link's name. So a link to another device can't have a name that differs from another one's only by case, and what is left of an earlier link with the same name is deleted before the new one begins.
- A phone offers no files to other devices. It makes the link itself (`push`; nobody else can for it) and sends what it leads to, into `@share/<link>/…`, after asking for each file whether the server has it (`POST /api/shares/{id}/have`).

**Limits.** What a device sends waits on the server until the visitor takes it, and the device's connection waits with it. So a file is asked for in pieces (`carrypiece.go`): 512 KB at first, and larger ones only for a visitor who took 8 MB and is fast. Someone slow costs well under a megabyte. After two minutes in which a visitor took nothing, it ends. At most 64 files at a time from one device (the relay lets twice as many through, so the owner's own requests have room), 128 in all and 12 for one visitor's address. A zip can't come in pieces and counts as four. Pages and thumbnails wait for one of 16 places for each device. Beyond that the visitor reads that it isn't available right now. Whoever reads a page slowly takes no place while doing so. What a header asks for that can't be asked in pieces (the last so many bytes, `If-Range`) is worked out with a `HEAD` first. Every five seconds a file or zip on its way looks whether the link was turned off or its device removed, and ends then; that the link ran out or reached its limit since doesn't end it, as with the server's own. Measured in one process with a Connect relay in between: 50 visitors at 70 KB/s took 43 MB together, both ends counted; the first byte came after 3.4 ms instead of 1.8 for a file of the server's own, and one download ran at 340 MB/s instead of 990 (`BURROW_SPEED=1 go test -run AnotherDeviceSpeed`).

**Only on a server of one's own.** `broker.Config.CarriesLinks` is refused for a server without users of its own program (`People`), which every public one is: it would see the files. `GET /api/shares/people` says `devices: true` where links can be made this way. Links made on a device before stay there and work as they did.
