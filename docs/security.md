# Security

To report a problem, see [SECURITY.md](../.github/SECURITY.md). No outside company has reviewed Netspline yet.

## In short

- Files stay on your devices. No service in between stores them.
- Between two of your devices everything is encrypted from end to end, whichever way it goes.
- Your NAS is one of your devices. Whoever controls it can reach what you share from your computers too. The same goes for its state folder.
- A link is opened in an ordinary browser. The server that hands it out can read what it sends, and so can Cloudflare if you use its tunnel.
- Someone with your password can sign in and add a device. Turn on the second step.

## Accounts

- Passwords are kept as bcrypt hashes. A second step with an authenticator app is there for everyone, with ten single-use recovery codes. An admin can require it.
- Changes to sign-in, people and email ask for a confirmation if you signed in more than ten minutes ago.
- Each request is checked against the folders that person may open. A link never shows more than its owner may share, and stops when the owner loses that right.
- Setup needs the key from the container's log.

| Guessing | Limit |
|---|---|
| Sign-in | 8 in 15 minutes for an address, 30 an hour for an account |
| Codes from an authenticator app | 10 in 15 minutes for an account |
| Passwords of links | 10 in 15 minutes for an address, 50 an hour for a link |
| Addresses of links | An address that tries 30 wrong ones in 15 minutes is blocked for 15 minutes |

## Links

- The random part has 12 characters, about 70 bits. A name you choose yourself is easier to guess, so add a password.
- Browsers and proxies are told to keep no copy.
- HTML and SVG files can't run scripts on your server's address.
- A download limit counts each browser once for a file. That browser can go on with the download for 6 hours.

## Files

- A path has to lie inside a folder you turned on and be spelled as on the disk. Symbolic links are never followed, even one put there after the check.
- Uploads get a hidden temporary name first, are written to disk and then renamed. They are turned away once less than 1% of the disk is free, at least 1 GB and at most 50 GB.
- With `:ro` on the mount, the system itself stops every change.

## On the way

- HTTPS with TLS 1.3 only. Post-quantum key exchange (X25519 with ML-KEM-768) is used wherever the other side has it. Plain HTTP gets a redirect or an error.
- Between devices, keys come from ML-KEM-768 and X25519 together, and data is encrypted with AES-256-GCM. Each message counts once.
- Port 47824 answers only with what is meant for outside: [Two ports](reach.md#two-ports).

## Devices

Each account has a list of its devices, and each entry is signed. Devices check the whole list themselves, so a server you don't own can't add one or hide that one was removed. With your own NAS as the server, the NAS may add devices, because it is one of them.

A key for an AI never reaches further than the person who made it, and only the folders ticked for it. It can't change passwords, people or settings.

## More

- The manual: [How it works](../internal/help/pages/how-it-works.md) and [How it's protected](../internal/help/pages/security.md)
- For developers: the trust model in [CONNECT.md](CONNECT.md#3-trust-internalaccount), the review and its open points in [DESIGN.md](DESIGN.md#15-security-review-tests-and-performance)
