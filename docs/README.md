# Docs

| To | Read |
|---|---|
| Install, update, back up | [Installing and updating](install.md) |
| Use it away from home, or send links to anyone | [Reaching it from outside](reach.md) |
| Change what isn't in the app | [Settings](settings.md) |
| Know what is protected and what isn't | [Security](security.md) |
| Let an AI use some of your folders | [AIs](ai.md) |
| Build it, test it, change it | [Building it](build.md) |

## Manual

It's at `/help` on your server, with pictures and a search. Its pages are also here on GitHub as plain text, where `{app}` stands for Netspline and `{server}` for the server:

- [The app in the browser](../internal/help/pages/server-app.md), [on a computer](../internal/help/pages/start-computer.md), [on Android](../internal/help/pages/start-android.md)
- [Folders in Explorer and Finder](../internal/help/pages/drive.md)
- [Send a link](../internal/help/pages/make-link.md), [receive files](../internal/help/pages/transfers.md)
- [Back up the phone's photos](../internal/help/pages/phone-sync.md)
- [Questions](../internal/help/pages/questions.md), and [all pages](../internal/help/pages)

## A server without files

If you have no NAS, a small rented server can connect your computers and phones without storing anything: [Run your own Connect server](../deploy/connect/README.md).

## Notes for developers

Long, and written for people who change the code.

| | |
|---|---|
| [CONNECT.md](CONNECT.md) | How devices find and trust each other: accounts, the protocol, links, AIs |
| [DESIGN.md](DESIGN.md) | How the server works inside: index, paths, links, users, the review of its security, measurements |
| [PRODUCT.md](PRODUCT.md) | A brief from December 2026 about a hosted service. There is none today |
| [CI.md](CI.md) | What GitHub Actions run, and on which machines |
