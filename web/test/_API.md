# What the web UI asks of a Burrow that serves Connect

With `BURROW_SERVE_CONNECT` the browser gets the app (`web/app`), at home and under the Connect
name. `web/app.js` stays for a Burrow without that line, and its calls stay for tabs that are open
during an update. What the app needs beyond the calls below is at the end, under "The app in the browser".

The calls `web/app.js` and `web/connect.js` make beyond what every Burrow answers, as `_mock.mjs`
answers them too. They are `connectRoutes` and `connectState` in `connecthost.go`; shapes marked
*as is* come from `appapi.go`.
Every call but the first needs a browser session (401 without one, and the page then shows the
sign-in form). Writes carry `X-Burrow: 1`. Errors are `{"error": "A sentence."}`.

## GET /api/state

As now, plus `connect`. **Leave the key out when the new line is absent:** the page then makes
none of the calls below and says Burrow. It is needed on every name and port, signed in or not.

```
"connect": {
  "name": "Netspline",                      product.Name; its presence is what turns everything on
  "url": "https://netspline.example.com",   BURROW_SERVE_CONNECT, no slash at the end
  // signed in only:
  "downloads": [{"platform": "windows", "version": "1.4.0", "url": "https://…", "size": "24 MB", "sha256": "…"}],
  // admins only:
  "home": "https://192.168.5.10:47823"      lan_url, else lan_seen, else ""
}
```

- `platform`: windows, mac, linux, android (site.Download with JSON names). An empty `url`, one that
  isn't https, or a missing platform shows "Not available yet".
- `home: ""` shows admins the hint about the home address. Leave the key out for others.
- Connect was asked for but didn't start: only to signed-in admins,
  `{"url": "…", "error": "A sentence."}` with **no `name`**. Settings shows it; nothing else changes.

## Signing in for a device

`LoginPage` is `/`. The page takes `/?next=<path>` when next matches `^/(signin|device)(\?|$)`, and
goes there after signing in, or at once when someone is signed in. `again=1` (in next's own query, or
beside it) shows the form anyway and is dropped from next. If next sends the browser back within ten
seconds, the page stays on the files instead of going round in circles.

`ApproveAt`: `https://<connect host>/?view=devices`. Joins show on every view.

## GET /api/app/state — as is, without `folders`

Used: `devices`, `joins`, `alerts`.

```
devices: [{"id", "name", "kind", "manager": bool, "this": bool, "online": bool,
           "link": "this" | "ready" | "home" | "direct" | "relay" | "offline",
           "last_seen": unix, "folders": count}]
joins:   [{"id", "kind", "created": unix, "ip"}]
alerts:  [{"about": "list" | "recovery" | "links", "text"}]      only "list" is shown
```

The NAS itself is the device with `"this": true`. `folders` of the NAS should count what this user can reach.
404 when the user has no account.

## GET /api/app/events — as is

`event: state` with `data: {}` at once and after every change. Must not be buffered by the proxy.

## Letting a device in

```
POST   /api/app/joins/{id}/open       {}                          as is
POST   /api/app/joins/{id}/approve    {"code": "482913", "password"?: "…"}
DELETE /api/app/joins/{id}                                        as is
POST   /api/app/invites               {"hours": 1, "password"?: "…"}
                                      200 {"code": "BJ-…@acct#host", "expires": unix, "qr": "data:image/png;base64,…"}
```

When the session is too old, a call that outlasts it is answered with **403** and a question. **Never
401:** the page takes that as signed out. `docs/CONNECT.md`, section 8, has which call is in which group.

- `{"code": "ok", "ok": "…", "title", "text", "error"}`: show title and text with OK and Cancel, then make
  the very same call again with the header `X-Burrow-OK: …`. It counts once and for that call only.
- `{"code": "password", "ways": ["google", "password"], "need"?, "title", "text", "error"}`: the person shows
  who they are in one of the ways, the first one being theirs. `POST /api/app/confirm` takes `{"password"}`,
  `{"code"}` or `{"pin"}`; for `google` and `apple` start with `for: "confirm"` and `popup: true` in a window
  of its own, and ask `POST /api/app/confirm {}` until it says yes. Then make the call again; the next ones
  don't ask for a while. Wrong: 403 with the same `code`, `wrong: true` and the ways that are left. Too many
  tries: 429. `need` is the first way, left out for a password. No ways: only `error`.

The `state` event may come before the answer to approve; the page waits for the answer.
`PATCH /api/users/{id}` with `password` or `reset_2fa` for oneself is 400; Settings has both.

## Devices

```
DELETE /api/app/devices/{id}          as is; the NAS itself: 403 with the reason
PATCH  /api/app/device                {"name": "…"}   admins only: the NAS's name on every account
```

## Google and Apple (`signinwith.go`)

```
/api/state: "connect": {…, "no_password"?: true,          signed in without a password: leave out the fields for it
  "signin"?: {"providers": [{"id": "google", "name": "Google"}], "note"?: "A sentence.", "code_for"?: "ben"}}
             only under the Connect name. note: how the last try ended. code_for: ask for the authenticator code
POST   /api/signin/start      {"provider", "for": "login"|"link"|"confirm"|"invite", "next"?, "invite"?, "popup"?}  {"url"}: go there
POST   /api/signin/code       {"code"}   {"next"}: go there. 401 wrong, 410 begin again
POST   /api/signin/invited    {"invite"} {"username"}, or 410. The link is /#invite=…
GET    /api/signin            {"providers", "linked": [{"id", "name", "email", "created", "used", "trusted", "on"}],
                               "password", "two_factor", "here", "url", "note"}   here: false at home, where linking can't work
PUT    /api/signin/asking     {"way": "provider"|"password"|"code"|"pin"|"ok", "pin"?}: how changes are confirmed; "asking": {"way", "ways"} in /api/signin
PATCH  /api/signin/linked/{id}      {"trusted", "code"}: that provider is enough without the code
DELETE /api/signin/linked/{id}      409 when it is the last way in
GET    /api/signin/providers        admins: [{"id", "name", "on", "from": "env"|"settings"|"", "redirect", "client_id", "team_id"?, "key_id"?, "has_secret", "error"?}]
PUT    /api/signin/providers/{id}   {"client_id", "secret"} or {"client_id", "team_id", "key_id", "key"}; an empty secret stays as it was
DELETE /api/signin/providers/{id}
POST   /api/users             {…, "invite": true} instead of a password: the user and "invitation": {"url", "expires"}
POST   /api/users/{id}/invite {"url", "expires"}: a new link, the earlier one ends
GET    /api/users             also "ways": ["password", "google"] and "invited": true
```

## /api/peer/{device}/api/…

The other device's own answers (`peerProxy`, as is), for: `ls`, `search`, `info`, `raw`, `thumb`, `zip`,
`uploads…`, `send…`, `fs/mkdir`, `fs/move`, `fs/delete`, `trash…`, `jobs/{id}`, `shares…`, `receives…`. Anything else 404.
`{device}` may be this server itself, by its id or as `this`.
A device that is off or doesn't answer: 503. One that isn't on the account: 404. A 401 from the
other device must not be passed on as 401 (same reason as above).

Uploads go in pieces of 4 MB, as the app sends them. After a 503 the page waits, asks `GET uploads/{id}` for the
offset and goes on, five times at most; any other error ends the upload.
Before a download the page asks `info`, so that a device that is off gives a sentence and not a page of JSON. `raw` is also asked for with `Range`.

## Tokens — as is

`POST` and `PATCH /api/tokens` carry `scope.devices` (`{"<device id>": ["Folder"]}`) and `scope.none_here`. The answer to `POST` has `closed: true` when `mcp_url` takes no keys until `public_mcp` is on.
With hosting off or not started they are sent back as they were, if the token had them.

## Files

`/assets/netspline.svg` is `web/app/icon.svg`; a test checks they are the same. It is served by
`handleAsset` like the rest, and isn't in `publicAssets`.

## Copying between devices

```
POST   /api/app/copy        {"from": {"device": "", "path": "PHOTOS/2026 Norway"}, "to": {"device": "<id>", "path": "Pictures/2026 Norway"}, "more": false}
                            200 {"id": "…"}
GET    /api/app/copy        [job], newest first: the person's own, until an hour after they ended
DELETE /api/app/copy/{id}   cancels it, or takes one that has ended off the list
```

`device` is empty for this server. `to.path` is the new file or folder itself. When both are folders
and `to.path` is there already, the 409 has `"folder": true`, and with `"more": true` the copy adds
what is missing there. Files with the same size and date count as there; others are never replaced,
they are in `problems`. Checked at once: 403 may
not write there, 404 isn't there or can't be opened, 409 the name is taken, 503 the device is off.
Then it runs on the server, page or no page:

```
{"id", "from", "to", "from_device"?, "to_device"?, "started", "ended"?,
 "state": "queued" | "counting" | "copying" | "waiting" | "done" | "failed" | "canceled",
 "away"?: "<id>"            with waiting: the device that is away. It goes on by itself
 "total", "done"            bytes
 "files", "files_done", "skipped"?,
 "problems"?: [{"path", "error"}]   what was left out, the first 20; path is below the copied folder
 "error"?}                  with failed
```

These aren't in `/api/jobs`, which API tokens and paired phones can read. A `state` event is sent when a
copy starts and ends; in between the page asks. The list is empty after a restart of the server.

## Links to other devices (docs/CONNECT.md section 11)

GET    /api/shares/people     {"providers", "mail", "devices": true}: links made here can lead to other devices
POST   /api/shares            {"device": "<id>", "path", "keep"?: true, …}   503 while the device is off
GET    /api/shares            also ?device=<id>&path=; such a link has "on_device", "keep", "pushed" (a phone sent the copy),
                              "waiting" (it opens when the device is back), "copy": "copying"|"waiting"|"failed", "copy_error"
PATCH  /api/shares/{id}       {"keep": true|false}

## AIs: Files and the drop-off (`aiadmin.go`, `aioauth.go`, `aidrop.go`)

`/api/state` has `"connect": {…, "ai": {"files": bool, "share": bool, "requests": 2}}` for whoever is
signed in: which ability is on (`share` is the drop-off), and how much waits for this person (requests for more time; for admins
also agents to allow). A `state` event is sent when that changes. Times are unix seconds, sizes bytes.
`password` below means the usual 403 `{"code": "password"}` when the sign-in is old.

Words: a share is something on its way, for a day at most. Nothing in names or screens suggests
storage: no folders to browse, no "my files", no library. People read "drop-off", never "share".

### The page to connect an AI: exists, `web/aiconsent.html`

A page of its own at `/?connect=<24 letters and digits>` under the Connect name; the server answers it
before the web UI. Without a session it goes to `/?next=/?connect=…`, so **the sign-in page has to let
exactly `^/\?connect=[a-z0-9]{24}$` through as `next`** (`nextStep` in connect.js does). `again=1`
beside `next` shows the form to someone who is signed in. A redesign may replace the page; it needs:

```
GET  /api/ai/asks/{id}   {"server": "files"|"share", "server_name": "Netspline", "user": "mara",
                          "files": bool, "dropoff": bool,   what can be given here; "max_hours", "space" (bytes) of the drop-off
                          "client": {"name", "host", "checked": bool, "local": bool, "back_to": "claude.ai"},
                          "before": [{"agent": "claude-7k3m9q", "name", "state", "last_used"}]      share
                                    [{"id": 7, "agent"?, "name", "last_used", "scope"}]             files; without id: an agent that can go on here
                          "waits": bool,        an admin has to allow a new agent
                          "share_on": bool}
                         400 {"error", "redirect"}: what is wrong. redirect "" : send the browser nowhere
                         410: over (ten minutes, or answered)
POST /api/ai/asks/{id}   {"allow": true, "name", "continue"?: "<agent>"}                            share
                         {"allow": true, "name", "connection"?: 7, "continue"?: "<agent>", "scope": scope}   files
                         {"allow": false}
                         200 {"redirect"}: go there. password; 400 "Choose at least one folder."
```

What it has to show: `host`, which for `checked: false` is the host that gets the answer, and then that nobody
checked the name. For those, "new" is chosen and nothing of `before` is filled in until the person picks it.
Beside that choice: it signs out what is connected under this name now.
`local`: "A program on the computer you are using now asks for this. Go on only if you just started it."
Newest of `before` first, and chosen if `checked`. `scope` needs a folder or `dropoff` here.

```
scope:   {"tools": {name: "off"|"ask"|"on"}, "folders": [path], "none_here"?: true, "devices"?: {device: [path]},
          "change": null (all it reads here) | [path], "device_change"?: {device: [path]},
          "dropoff"?: true, "hub"?: true (keys: calls name their AI), "api": bool}
```

`GET /api/ls?path=` has `writable`, the names at the top in which this person can change something.
`GET|PUT /api/app/ai-change {"allowed": bool}`: may AIs that are connected to other devices change files here
(password to turn it on). `GET /api/peer/<device>/api/ai-change` asks it of another device; 404 from an older one.

### The owner's page

```
GET    /api/ai            {"address": where to add an AI, "servers": {"files": {"on", "address"}, "share": {"on", "address", "problem"}},   problem: a sentence, why it can't run
                           "max_hours": 24, "used": {"bytes", "of"},
                           "agents": [agent], "connections": [connection], "groups": [group], "requests": [request],
                           admins only: "settings": settings, "others": [agent with "user", without "last_ip"]}
agent:      {"id", "name", "state": "on"|"waiting"|"off", "created", "last_used", "last_ip", "sent", "got", "held", "connected": bool,
             "token"?: the key it has, "named"?: true for one of a hub's AIs, also one that never called (last_used 0).
             One its hub doesn't have now isn't in the list; a group can still have its ID}
connection: {"id", "server", "client", "host", "name", "created", "last_used", "agent"?, "token"?, "scope"? (at /mcp)}
group:      {"name", "agents": ["<id>"]}
request:    {"share", "title", "bytes", "from": {"id", "name"}, "by": {"id", "name"}, "why", "hours", "asked", "ends"}
settings:   {"files_on", "share_on", "links", "approve", "max_hours", "total_mb", "share_mb", "agent_mb", "agent_day_mb"}

PATCH  /api/ai/settings          admins: any of settings; answers with all. password when it turns on files, share or links
                                 max_hours is 1 to 24. links: false means connected agents only, and closes existing links until it is on again. approve: new agents of others wait
PATCH  /api/ai/agents/{id}       {"name"?, "state"?: "on"|"off", "end_shares"?: true}; answers with the agent
                                 ask "End what it shared too?" when turning one off. waiting to on: admins only.
                                 someone else's (admins): only state, and off makes it wait for an admin
DELETE /api/ai/agents/{id}       with its sign-in, its folders and everything it left. One with a key: DELETE /api/tokens/{token}
DELETE /api/ai/connections/{id}  ends the sign-in; an agent stays with what it shared, ?end_shares=1 ends that too (ask).
                                 one at /mcp is gone with its folders, and what it shared from them ends; its agent stays
PATCH  /api/tokens/{token}       name, folders and tools of a connection to Files, as for a token (OK; not without folders or the drop-off)
GET    /api/tokens/tools         has share_with_agents while Share is on
GET    /api/tokens/{token}/activity   what a connection to Files did
PUT    /api/ai/groups/{name}     {"agents": ["<id>"]}, at least one; answers with all groups. Names: a-z 0-9 -, 30 at most
DELETE /api/ai/groups/{name}     answers with all groups
```

The page should say: a connector added on claude.ai is one agent for the whole Claude account, on the
web, the desktop, the phone and Claude Code. To make one computer an agent of its own, add it there:
`claude mcp add --transport http netspline <address>`, then `/mcp` to sign in. For Claude's shell
the server's name has to be allowed: Settings, Capabilities, Allowed websites.

### Shares, and more time

```
GET    /api/ai/shares            the person's own, those going on first; ended ones for 30 days, with files for one
  {"id", "title", "note", "from": {"id", "name"}, "to": [{"id", "name", "got": unix or 0}],
   "files": [{"n", "name", "bytes", "received", "complete"}], "bytes", "link": bool, "end_when_received": bool,
   "state": "waiting_for_files"|"copying"|"ready"|"ended", "created", "ends", "ended", "why", "request"?: request}
GET    /api/ai/requests          {"max_hours": 24, "requests": [request]}
PATCH  /api/ai/shares/{id}       {"hours": 24}: this much longer, from its present end; without hours: what was asked for
                                 {"refuse": true}: no. Answers with the share. 400 over max_hours, 404 ended
DELETE /api/ai/shares/{id}       end it now; its files are deleted for good
GET    /api/ai/log?before=<id>&agent=<id>    100 at a time, newest first
  {"id", "ts", "agent", "name", "kind", "share", "detail", "bytes", "ip"}
```

`agent` in the log is an agent's ID, `files:<token>` for a connection to Files, or empty for the person or
someone with a link. `kind`: connected, waiting, declined, disconnected, copied (someone used a copy of a
sign-in, so it was ended), renamed, allowed, turned_off, removed, shared, ready, got, wrong_secret (`bytes`
is how many), asked, extended, refused, ended; of a hub's AIs also added, gone, back.

**Phones and computers of the account** may call `GET /api/ai/requests` and `PATCH /api/ai/shares/{id}`
too, through their channel (`/api/peer/<this server>/api/ai/…` in the app). API tokens can't call any of this.

## The app in the browser (`appweb.go`)

```
GET  /, /app/{file}             the app. web/app/main.js turns ?view=…&path=… of the page before into its own places
GET  /api/app/state             also "moving": how many transfers run, "free" and "total" of a device (bytes; admins for this server), and
                                "host": {"user", "admin", "link_hours", "favorites": 3 (how many), "ways": ["google"], "ai": {"files", "share", "requests"} as in /api/state and "asks": [request], "agents": [{"id", "name", "user"? (someone else's)}] that wait for an admin, "folders": [{"name", "ok", "files", "bytes", "path"? (admins)}]}
                                host is there only in the browser of a server. Another "version" than before: the page loads itself once
GET  /api/app/search?q=&kind=   all devices: {"results": [entry with "device"], "missing": ["<id>"]}
GET  /api/app/receives?here=1   links that take files and what comes in through each, file drops included; without here=1 of all devices
POST /api/app/copy/{id}         {"action": "pause"|"resume"}. Paused stays paused through a restart. 409: it is just stopping
                                a job also has "speed" (bytes a second), "link": "home"|"direct"|"relay"
POST /api/app/stun              admins: {"stun_ok", "stun_note"}: asks the helper, or says whether anyone from outside has reached the own port
GET, PUT /api/settings          also "google", "apple" (the address linked or ""), and for admins "stun": "own"|"helper"|"off", "stun_helper", "stun_ok", "stun_note"
GET  /api/users                 also "google", "apple"
```

**Links for certain people.** `GET shares/people` gives `{"providers": [{id, name}], "mail": bool}`, or 404 where links can't be limited
(older versions, computers). `POST shares` takes `people` (1 to 50 addresses, left out for anyone) and `mail_people: true`;
`PATCH shares/{id}` takes `people` (an empty list: nobody) or `anyone: true`. A limited link has `limited: true` and `people`, its events `who`.
More kinds of events: `refused`, `mailed`, `mail-failed`. An older version takes `people` and ignores it, so ask first.

**Links that take files.** `POST shares` with `"mode": "receive"` and `path`, `label`, `note`, `sort` (`""`, `"sender"`, `"day"`),
`max_bytes`, `expires_hours` or `expires_at`. A code is its own password, so with a password it is
`"mode": "drop"` with a `path`: the page under `/s/`, for browsers, into that folder (sorted by day at most). A drop without `path`
goes below `/drop` as before, for admins only, and says `"outside": true`.
`PATCH shares/{id}` takes `path`, `sort`, `max_bytes` too, for older drops as well. The link stays, what is halfway goes on in
the new folder (or begins again when that is on another disk), and with `"move": true` what has arrived goes there as well.
Both the person and the link's owner must be allowed to add and share there. A link stays on its device.
