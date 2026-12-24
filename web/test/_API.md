# What the web UI asks of a Burrow that serves Connect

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

When the session is too old: **403** `{"error": "…", "code": "password"}`. The page then shows a password
field and sends the same call again with `password`. A wrong password is 403 with the same `code`
and an error that says so. **Never 401:** the page takes that as signed out. Too many tries: 429.
Check the password before the digits. A right password should make the session count as fresh, so
that the next approval doesn't ask again.
The `state` event may come before the answer to approve; the page waits for the answer.

The same 403 also answers the calls that give access for longer than the session lasts: `POST` and
`PATCH /api/users`, `POST /api/tokens`, `PATCH /api/tokens/{id}` with a scope, `POST /api/devices/pair`,
and `PUT /api/settings` when it turns on `public_ui` or `public_mcp`. They have no place for a password
(in `/api/users` it is the new one), so the page asks in a dialog, sends
`POST /api/app/confirm {"password": "…"}` and makes the call again.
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
POST   /api/signin/start      {"provider", "for": "login"|"link"|"confirm"|"invite", "next"?, "invite"?}  {"url"}: go there
POST   /api/signin/code       {"code"}   {"next"}: go there. 401 wrong, 410 begin again
POST   /api/signin/invited    {"invite"} {"username"}, or 410. The link is /#invite=…
GET    /api/signin            {"providers", "linked": [{"id", "name", "email", "created", "used", "trusted", "on"}],
                               "password", "two_factor", "here", "url", "note"}   here: false at home, where linking can't work
PATCH  /api/signin/linked/{id}      {"trusted", "code"}: that provider is enough without the code
DELETE /api/signin/linked/{id}      409 when it is the last way in
GET    /api/signin/providers        admins: [{"id", "name", "on", "from": "env"|"settings"|"", "redirect", "client_id", "team_id"?, "key_id"?, "has_secret", "error"?}]
PUT    /api/signin/providers/{id}   {"client_id", "secret"} or {"client_id", "team_id", "key_id", "key"}; an empty secret stays as it was
DELETE /api/signin/providers/{id}
POST   /api/users             {…, "invite": true} instead of a password: the user and "invitation": {"url", "expires"}
POST   /api/users/{id}/invite {"url", "expires"}: a new link, the earlier one ends
GET    /api/users             also "ways": ["password", "google"] and "invited": true
```

`403 {"code": "password"}` may carry `need`: `code` (send the authenticator code as `password`), or `google` / `apple`
(start with `for: "confirm"`). They are for people without a password.

## /api/peer/{device}/api/…

The other device's own answers (`peerProxy`, as is), for: `ls`, `search`, `info`, `raw`, `thumb`, `zip`,
`uploads…`, `fs/mkdir`, `fs/move`, `fs/delete`, `trash…`, `jobs/{id}`. Anything else 404.
A device that is off or doesn't answer: 503. One that isn't on the account: 404. A 401 from the
other device must not be passed on as 401 (same reason as above).

Uploads go in pieces of 4 MB, as the app sends them. After a 503 the page waits, asks `GET uploads/{id}` for the
offset and goes on, five times at most; any other error ends the upload.
Before a download the page asks `info`, so that a device that is off gives a sentence and not a page of JSON. `raw` is also asked for with `Range`.

## Tokens — as is

`POST` and `PATCH /api/tokens` carry `scope.devices` (`{"<device id>": ["Folder"]}`) and `scope.none_here`.
With hosting off or not started they are sent back as they were, if the token had them.

## Files

`/assets/netspline.svg` is `web/app/icon.svg`; a test checks they are the same. It is served by
`handleAsset` like the rest, and isn't in `publicAssets`.

## Copying between devices

```
POST   /api/app/copy        {"from": {"device": "", "path": "PHOTOS/2026 Norway"}, "to": {"device": "<id>", "path": "Pictures/2026 Norway"}}
                            200 {"id": "…"}
GET    /api/app/copy        [job], newest first: the person's own, until an hour after they ended
DELETE /api/app/copy/{id}   cancels it, or takes one that has ended off the list
```

`device` is empty for this server. `to.path` is the new file or folder itself. Checked at once: 403 may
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
