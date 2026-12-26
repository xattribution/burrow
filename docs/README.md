# Docs

- [Install, update, back up and remove Netspline](install.md)
- [Reach it from outside your home](reach.md), which you also need for the apps and for links to other people
- [Settings](settings.md) that are not in the app
- [Security](security.md)
- [Let an AI use some of your folders](ai.md)
- [Build it from the source](build.md)

## Manual

Your server has the manual at `/help`, with pictures and a search. You can also read its pages here on GitHub as plain text, where `{app}` stands for Netspline and `{server}` for the server.

- The app [in the browser](../internal/help/pages/server-app.md), [on a computer](../internal/help/pages/start-computer.md) and [on Android](../internal/help/pages/start-android.md)
- [Folders in Explorer and Finder](../internal/help/pages/drive.md)
- [Send a link](../internal/help/pages/make-link.md)
- [Receive files](../internal/help/pages/transfers.md)
- [Back up the phone's photos](../internal/help/pages/phone-sync.md)
- [Questions](../internal/help/pages/questions.md)
- [All pages](../internal/help/pages)

## A server without files

If you have no NAS, a small rented server can connect your computers and phones without storing any files. See [Run your own Connect server](../deploy/connect/README.md).

## Notes for developers

These are long, and only useful if you want to change the code.

| File | What it covers |
|---|---|
| [CONNECT.md](CONNECT.md) | How devices find and trust each other, with accounts, the protocol, links and AIs |
| [DESIGN.md](DESIGN.md) | How the server works inside, with the index, links, users, the security review and measurements |
| [PRODUCT.md](PRODUCT.md) | A brief from December 2026 about a hosted service, which doesn't exist today |
| [CI.md](CI.md) | What GitHub Actions run, and on which machines |
