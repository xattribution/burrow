---
title: Your own server
about: Messages of your own Connect server and of apps that use it, with what to do about each.
for: connect, computer, android
words: connect server error, server won't start, settings need work, certificate failed, port 443 in use, redirect uri mismatch, can't reach server, let's encrypt error, docker logs, something else answers at, no server found
related: own-connect, own-logins, own-connect-settings, trouble-reach
---

Start with `docker compose run --rm connect check` in `deploy/connect`, then `docker compose logs`. Between them they name nearly every problem.

## An app can't use the server

| What you see | What to do |
|---|---|
| no server found at connect.example.com. Check the address, and that the server is running | Open `https://connect.example.com/v1/config` in a browser on the same device. If that fails too, it's the address, the DNS record, the firewall, or the server is down |
| no {app} server found at connect.example.com, something else answers there. Check the address | A router, a proxy or another website answers. Check where port 443 leads |
| the certificate of connect.example.com isn't trusted on this computer. Give the server a trusted one, for example from Let's Encrypt | The certificate is self-made or for another name. Apps don't accept that |
| http:// only works for a server on this computer. Use https:// instead | Leave `http://` out, and give the server a certificate |
| type only the server's name, like connect.example.com | Leave out everything after the name |
| cancel signing in first, then change the server | Choose **Cancel**, then choose the server |
| this copy of the app has no server of its own | This build comes without one. Type an address under **Use my own server** |
| this copy of the app has no server yet. Choose Use my own server, or set BURROW_CONNECT_URL for a container | As it says |
| this device is already on an account | Sign out first. The server can only be changed without an account |
| This server has no way to sign in yet. Set one up on the server first. | Set up [a way to sign in](own-connect-settings#signing-in) on the server: usernames and passwords, Google or Apple |

At home only: if devices can open the address from outside but not from inside, your router doesn't lead its own address back in. Give the name the server's local address in your home DNS. Port 443 has to answer there too.

## Signing in fails

- **Forgot the password?** [Set a new one](own-logins#set-a-new-password-for-someone) on the server.
- **It asks for a setup key?** Nobody has a login yet. [The key is in the log](own-logins#the-first-login).
- **Sign in with a password** is missing: Google or Apple is set up, and that turns passwords off. `BURROW_CONNECT_PASSWORDS=1` [turns them on](own-logins#turn-passwords-on-or-off).
- Google says that the redirect address doesn't match: it has to be exactly `https://connect.example.com/signin/google/callback` in the Google Cloud console.
- Google says that access is blocked: publish the app under **Audience**, or add the person as a test user.
- After setup, the website says "You don't have a {app} account yet". That's right with Google or Apple: those accounts are made in the app.

## The server doesn't start

It lists everything that's wrong at once:

```
burrow-connect: the settings need work:
  - set BURROW_CONNECT_URL to the public address, like https://connect.example.com
  - BURROW_CONNECT_PASSWORDS is 1, 0 or empty
```

| Message | What to do |
|---|---|
| set BURROW_CONNECT_URL to the public address, like https://connect.example.com | Do that. Without a port and without a path |
| the public address must look like https://connect.example.com, not … | Correct it as shown |
| public address must start with https:// | The same |
| the public address must start with https://. Plain http only works on 127.0.0.1 | The same |
| write the public address in lower case | The same |
| BURROW_CONNECT_PASSWORDS is 1, 0 or empty | Write one of these. Empty suits most servers |
| set up at least one way to sign in: Google or Apple, or leave BURROW_CONNECT_PASSWORDS empty for usernames and passwords | Passwords are turned off with `0`, and there's nothing else. Do one of the two |
| set up at least one way to sign in: a username and password, Google or Apple | The same |
| a server with payments doesn't take passwords: leave BURROW_CONNECT_PASSWORDS empty, or remove the BURROW_CONNECT_STRIPE_ settings | Decide for one of the two |
| a server with payments doesn't take passwords. Use Google or Apple to sign in | The same |
| a server with payments needs Google or Apple to sign in | Set up one of them, or remove the `BURROW_CONNECT_STRIPE_` settings |
| Google sign-in also needs BURROW_CONNECT_GOOGLE_CLIENT_SECRET | A group of settings is incomplete. Add the one it names, or empty them all |
| sign-in with google isn't fully set up | The same |
| sign-in with google has no secret | The same |
| that isn't the .p8 key file Apple gives out | Use the file you downloaded from Apple, unchanged |
| set BURROW_CONNECT_STRIPE_KEY or BURROW_CONNECT_STRIPE_KEY_FILE, not both | Keep one of the two |
| Stripe needs a key, a webhook secret and a monthly price | Fill in all three, or none |
| BURROW_CONNECT_RELAY_GB must be a number, not "lots" | Write only digits |
| BURROW_CONNECT_RELAY_SLOW_MBIT is too low to be usable | Use 1 or more |
| BURROW_CONNECT_STUN must be host:port, separated by commas | Such as `stun.example.com:3478` |
| BURROW_CONNECT_RELAYS must be https addresses, separated by commas | Check each address |
| BURROW_CONNECT_TRUSTED_PROXIES: "proxy" isn't an address or network | Use an address such as `172.18.0.2` or a network such as `172.18.0.0/16`, not a name |
| Let's Encrypt only checks port 443. Leave the port out of BURROW_CONNECT_URL, or give a certificate with BURROW_CONNECT_TLS_CERT and BURROW_CONNECT_TLS_KEY | As it says |
| the certificate didn't load: … | The file is missing, not readable for the container, or the key doesn't belong to it |
| share links need this server's own TLS port: set BURROW_CONNECT_ADDR, or leave BURROW_CONNECT_LINKS_DOMAIN empty. An HTTP proxy can't pass them on | Decide for one of the two |
| the share links domain must not contain the server's own address: a page someone shares could then act on the server's cookies | Use a second domain for links |
| BURROW_CONNECT_DEV is 1 or empty | Leave it empty |
| the developer sign-in has no password, so it only runs with a public address on 127.0.0.1 | Leave `BURROW_CONNECT_DEV` empty on a real server |
| the developer sign-in has no password, so the server must listen on 127.0.0.1 | The same |
| the folder /data doesn't exist | Check the volume in `compose.yaml` |
| another burrow-connect seems to be running: … | Stop the other one, or give this one its own `BURROW_CONNECT_HEALTH_ADDR` |

If the port is in use, another web server has 443. Either move that one, or [put a proxy in front](own-connect#behind-a-reverse-proxy).

## The certificate doesn't come

Let's Encrypt has to reach your server on port 443 under its name. Check that the DNS record shows the right address, that no proxy such as Cloudflare's orange cloud is in front, and that the port is open. Wait before you try many times: failed tries are limited.

## Commands

| Message | What to do |
|---|---|
| the server isn't running | Start it with `docker compose up -d` |
| the server answered 500 | Look at the log |
| stop the server first | `docker compose down`, then restore |
| that file isn't a backup of this server, or it is damaged. Nothing was changed | Use another backup |
| connect.db already exists | Choose another name for the backup file |
| there is no command "backups" | `burrow-connect` without a word after it runs the server. The [commands](own-connect-settings#commands) are listed |
| unknown option --help | The app's own program only knows a few options. Open {app} from its icon |

## In the log

Lines such as "accounts.google.com answered 400 … to the code" or "couldn't get google's keys: …" mean that the server had trouble with Google or Apple while someone signed in. If it's always the same, the client secret or the Apple key has changed. If it's rare, it was their network or yours.
