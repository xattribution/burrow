---
title: Addresses the app answers
about: For people who write scripts or look at the source, the HTTP addresses of the app on a computer and of the program that has the files.
for: computer, server
words: api, rest, http, endpoints, curl, developer, script, integration, webhook, json, reference
related: ai-tools, ai-agents, security
---

If you want an AI or a script to work with your files, start with [a key](ai-access) and the address `/mcp`. It's made for that, and it's limited to the folders you pick. Everything else here is what {app}'s own window uses. It can change without notice.

## Rules

- The app on a computer listens only on that computer, at `127.0.0.1`.
- Everything under `/api/` needs the session that opening the app from its icon gives. Another web page can't use it.
- Requests that change something need the header `X-Burrow: 1`.
- Answers are JSON. A mistake is `{"error": "a sentence"}` with a fitting status. The sentences are explained under troubleshooting.
- On a self-hosted server, a token made for it can use the file addresses too, as `Authorization: Bearer` and the token.

## For AI apps

| Address | What it does |
|---|---|
| `/mcp` | The Model Context Protocol over HTTP, with a key. See [the tools](ai-tools) |
| `GET /api/tokens`, `POST /api/tokens` | List keys, make one |
| `PATCH /api/tokens/{id}`, `DELETE /api/tokens/{id}` | Change one, end one |
| `GET /api/tokens/{id}/activity` | What it did |
| `GET /api/tokens/tools` | The tools a key can have |

## Files

On a computer these are reached through `/api/peer/{device}/api/…`, with the ID of any device on your account, or `this`. For example `/api/peer/this/api/ls?path=Photos`.

| Address | What it does |
|---|---|
| `GET /api/ls` | List a folder: `path` |
| `GET /api/info` | Details of one file or folder |
| `GET /api/raw` | The file itself. It answers ranges. `dl=1` makes it a download |
| `GET /api/thumb` | A small picture of it |
| `GET /api/zip` | A folder as a zip |
| `GET /api/search` | Search names: `q`, `kind`, `limit` |
| `GET /api/changes` | What was added, changed or deleted lately |
| `POST /api/fs/mkdir`, `POST /api/fs/move`, `POST /api/fs/delete` | Make a folder, move or rename, delete |
| `GET /api/jobs`, `GET /api/jobs/{id}` | Copies that run in the background |
| `GET /api/trash` | What was deleted in the last 30 days |
| `POST /api/trash/{id}/restore`, `DELETE /api/trash/{id}` | Put it back, delete it for good |
| `GET /api/favorites`, `POST /api/favorites`, `DELETE /api/favorites` | Favorites |

### Uploads

An upload goes in pieces, so it can go on after a break.

1. `POST /api/uploads` with the folder, the name, the size and what to do if the name is taken. The answer has an ID.
2. `PUT /api/uploads/{id}` with `offset` and up to 64 MB, again and again. The answer has the next offset.
3. `POST /api/uploads/{id}/finish`.

A file of up to 1 MB can also go in one request: `PUT /api/uploads` with `dir`, `name`, `size`, `mtime`, `sha256` and `conflict` in the address and the file as the body.

`GET /api/uploads/{id}` says how far it got, `DELETE /api/uploads/{id}` cancels it.

### Sync

`GET /api/sync/list`, `GET /api/sync/changed` and `GET /api/sync/hash` are what the phone uses to compare folders.

## Links

| Address | What it does |
|---|---|
| `GET /api/shares`, `POST /api/shares` | List links, make one |
| `GET /api/shares/people` | Whether links here can be [for certain people](link-people). Then `POST` takes `people` (a list) and `mail_people`, and `PATCH` takes `people` or `anyone` |
| `PATCH /api/shares/{id}`, `DELETE /api/shares/{id}` | Change or turn off, delete |
| `GET /api/shares/{id}/events` | Who opened it |
| `GET /api/shares/{id}/qr.png` | Its QR code |
| `GET /api/shares/{id}/items`, `POST /api/shares/{id}/items`, `DELETE /api/shares/{id}/items` | What's in a link to several things |
| `/s/{id}`, `/s/{id}/{action}` | The page other people see. The actions are `dl`, `raw`, `thumb`, `zip`, `auth` and `upload` |

## The app on a computer

| Address | What it does |
|---|---|
| `GET /api/app/state` | Everything the window shows: devices, folders, account, drive |
| `GET /api/app/events` | Says when the state changed |
| `POST /api/app/signin`, `DELETE /api/app/signin` | Start or cancel signing in |
| `PUT /api/app/server`, `DELETE /api/app/server` | Use another Connect server, or the usual one |
| `POST /api/app/join`, `POST /api/app/recover`, `POST /api/app/startover` | Join with a code, recover, start over |
| `POST /api/app/approval` | The answer to "does the other device say Approved" |
| `POST /api/app/joins/{id}/open`, `POST /api/app/joins/{id}/approve`, `DELETE /api/app/joins/{id}` | Review, approve or turn down a new device |
| `POST /api/app/check` | After a recovery: these devices are mine |
| `POST /api/app/invites` | Make a join code |
| `PATCH /api/app/device`, `DELETE /api/app/devices/{id}` | Rename this device, remove one |
| `POST /api/app/recovery`, `POST /api/app/recovery/saved` | Make a recovery code, say it's saved |
| `GET /api/app/browse` | Folders on this computer, for choosing one |
| `POST /api/app/folders`, `DELETE /api/app/folders/{name}` | Share a folder, stop sharing it |
| `GET /api/app/search` | Search all devices |
| `POST /api/app/drive` | Turn the drive on or off |
| `GET /api/app/drive/outbox`, `POST /api/app/drive/outbox/{id}` | Changes still to send |
| `GET /api/app/autostart`, `POST /api/app/autostart` | Start with the computer |
| `POST /api/app/open`, `POST /api/app/save`, `POST /api/app/show` | Open a web page, save to Downloads, show a file |
| `DELETE /api/app/notice` | The notice about links was read |
| `POST /api/app/signout` | Sign out |

## On a self-hosted server

It has more addresses, for its own web pages: people, settings, connections and numbers. They're listed here when those pages are described.

## The Connect server

Its API is for devices, and every request is signed with a device's key. `GET /v1/config` is open to anyone and shows the server's version and how people sign in there. `docs/CONNECT.md` in the source describes the rest.
