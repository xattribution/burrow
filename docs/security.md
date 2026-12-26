# Security

No outside company has reviewed Netspline yet. If you find a problem, please [report it in private](../.github/SECURITY.md).

## Who can see your files

Your files stay on your devices, and no service in between stores them. What two of your devices send each other is encrypted from end to end, even when it passes through a server.

Your NAS counts as one of your devices, so someone who controls it or has a copy of its state folder can also reach what you share from your computers.

People open links in an ordinary browser, so the server that hands out a link can read what it sends. Cloudflare can too, if you use its tunnel.

Someone who has your password can sign in and add a device, so set up an authenticator app as a second step.

## Accounts

The first account can be made only with the setup key from the container's log. Passwords are stored as bcrypt hashes. Everyone can add a second step with an authenticator app, which comes with ten single-use recovery codes, and an admin can require it. If you signed in more than ten minutes ago, you have to confirm changes to sign-in, people and email.

Netspline checks each request against the folders that person may open. A link can't show more than its owner may share, and it stops working when the owner loses that right.

These limits slow down guessing:

| What is guessed | Limit |
|---|---|
| Sign-in | 8 tries in 15 minutes from one address, 30 an hour for one account |
| Codes from an authenticator app | 10 tries in 15 minutes for one account |
| Passwords of links | 10 tries in 15 minutes from one address, 50 an hour for one link |
| Addresses of links | After 30 wrong ones in 15 minutes, an address is blocked for 15 minutes |

## Links

The random part of a link has 12 characters, or about 70 bits. If you choose the name yourself, it is easier to guess, so add a password.

Browsers and proxies are told not to keep a copy of what a link shows. HTML and SVG files behind a link can't run scripts on your server's address. A download limit counts each browser once per file, and that browser can continue the download for 6 hours.

## Files

Netspline opens a file only if it is in a folder you turned on and its path is spelled exactly as it is on the disk. It doesn't follow symbolic links, including ones added while a file is being opened.

An upload is written to disk under a hidden temporary name and renamed when it is complete. Uploads are refused when less than 1% of the disk is free, with a minimum of 1 GB and a maximum of 50 GB.

If you mount your files with `:ro`, the operating system prevents every change.

## Connections

The server accepts only HTTPS with TLS 1.3, and plain HTTP gets a redirect or an error. It uses post-quantum key exchange (X25519 with ML-KEM-768) when the other side supports it.

Between devices, the keys come from ML-KEM-768 and X25519 together, and the data is encrypted with AES-256-GCM. A message that is sent a second time is refused.

[Two ports](reach.md#two-ports) explains what can be reached on port 47824.

## Devices and AIs

Each account has a list of its devices, and every entry is signed. The devices check the whole list themselves, so a server you don't own can't add a device or hide that one was removed. If your own NAS is the server, it can add devices, because it is one of them.

An AI can open only the folders you ticked for it, and only if the person who added it can open them too. It can't change passwords, people or settings.

## Read more

The manual explains [how it works](../internal/help/pages/how-it-works.md) and [how it is protected](../internal/help/pages/security.md). For developers, the trust model is in [CONNECT.md](CONNECT.md#3-trust-internalaccount), and the security review with its open points is in [DESIGN.md](DESIGN.md#15-security-review-tests-and-performance).
