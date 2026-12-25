---
title: Reach your server through a Cloudflare tunnel
about: One small app beside {server} leads both of its addresses in, without a port opened on your router. How to set it up, and what Cloudflare can see.
for: server
words: cloudflared, cloudflare tunnel, zero trust, argo tunnel, no port forward, cgnat, orange cloud, origin server name, ca pool, no tls verify, 502 bad gateway, error 1033, error 524, error 413, bot fight mode, trusted proxies, real ip, websocket
related: burrow, burrow-connect, burrow-settings, security
---

`cloudflared` is a program from Cloudflare that runs on the NAS and keeps a connection to Cloudflare open. Visitors go to Cloudflare, and what they ask for comes in through that connection. Nothing on your router has to be opened, and it also works if your provider gives you no address of your own. You need a domain that uses Cloudflare.

First read [what Cloudflare can see](#what-cloudflare-can-see). If you don't want that, use [your own proxy](burrow#open-it-to-the-internet).

## Set up the tunnel

1. In the Cloudflare dashboard, open **Networking**, **Tunnels** and choose **Create a tunnel**. Copy the token it shows, the long text after `--token`.
2. On the NAS, copy {server}'s certificate into a folder of its own, so `cloudflared` can check that it talks to your {server}. Use your own paths:

   ```
   mkdir -p /mnt/pool/apps/cloudflared
   cp /mnt/pool/apps/burrow/state/tls/burrow.crt /mnt/pool/apps/cloudflared/
   ```

   Copy only this file. The folder it comes from also has the key, which nobody else should get.
3. Install `cloudflared`. In TrueNAS, open **Apps**, **Custom App**, **Install via YAML** and paste this with your token:

   ```
   services:
     cloudflared:
       image: cloudflare/cloudflared:latest
       restart: unless-stopped
       command: tunnel --no-autoupdate run
       environment:
         TUNNEL_TOKEN: <your token>
       volumes:
         - /mnt/pool/apps/cloudflared:/certs:ro
   ```

4. Wait until the dashboard shows the tunnel as **Healthy**.

## Add the two addresses

Do this once for the name of your share links, such as `share.example.com`. If your {server} is also [the server for your devices](burrow-connect), do it again for that name, such as `netspline.example.com`. Both lead to the same port. {server} tells them apart by the name.

1. In the tunnel, choose **Routes**, **Add route**, **Published application**.
2. Enter the name. Use one word before your domain: Cloudflare's free certificate doesn't cover `a.b.example.com`.
3. As **Service URL**, enter `https://192.168.1.20:47824` with the address of your NAS. It has to be `https`, and port 47824, not 47823.
4. In the settings for the connection to the origin, set:

   | Setting | Value |
   |---|---|
   | Origin Server Name | `burrow` |
   | CA Pool | `/certs/burrow.crt` |
   | Disable TLS certificate verification | off |
   | HTTP Host Header | empty, so {server} sees the name that was asked for |

5. Save it.

If you gave {server} a certificate of your own with `BURROW_TLS_CERT`, enter the name in that certificate as **Origin Server Name**. Leave **CA Pool** empty if it is from Let's Encrypt.

**Without the check:** you can turn on **Disable TLS certificate verification** instead of the two values above. The connection is still encrypted, but `cloudflared` then believes whoever answers at that address. As long as both run on the same NAS, this traffic doesn't leave the machine, and only someone who already controls the NAS or its network could step in between. On two machines, do the check.

## Name the tunnel in your settings

To {server}, everything now comes from `cloudflared`. Until you name it, all visitors count as one, and someone who guesses passwords can lock everyone out.

1. Open one of the new addresses in a browser.
2. At home, open `https://<address of the NAS>:47823` and choose **Settings**. Under **Name your proxy** is the address and the line to add. It's often one like `172.16.3.1`, not the address of the NAS.
3. Add the line under `environment:` in the container's settings and start it again. The message is then gone.

Docker can give an app another address when it is installed again. If the message comes back, put in the new address, or name Docker's whole range: `BURROW_TRUSTED_PROXIES: 172.16.0.0/12`. That trusts every container on the NAS to say who a visitor is.

## Settings at Cloudflare to check

- **Network, WebSockets:** on. Your devices connect with them.
- **Security, Bot Fight Mode:** off. It takes apps for robots, and the free one has no exceptions. With **Super Bot Fight Mode**, set **Definitely automated** to **Allow**.
- **Access:** no login from Cloudflare in front of these two names. Apps and people with a link can't pass it.
- **Cache Rules:** none that keeps everything for these names or ignores what the server says.

Then set the addresses in {server} as usual: **Public address** under **Settings**, and `BURROW_SERVE_CONNECT` for your devices. Devices at home don't go through Cloudflare once the NAS [knows its home address](burrow-connect#turn-it-on). A browser does: see [The browser at home](burrow-connect#the-browser-at-home).

## What Cloudflare can see

Cloudflare opens the encrypted connection and closes it again, so that it can pass requests on. That isn't different from any other proxy run by someone else.

| What | Can Cloudflare read it? |
|---|---|
| Files someone opens or sends through a link | Yes, with their names, and the link's password |
| Everything in the browser under these addresses, with your username and password | Yes |
| What an AI asks for and gets | Yes |
| Files between your computers, your phone and the NAS in {app} | No. They're encrypted from device to device. Cloudflare sees which device talks to which, when, and how much |
| The phone app paired with a QR code | No, for the same reason |

The last two rows are about what passes by. Whoever has your password or your signed-in browser session can sign in as you and open what you can open there, also files on your computers. Cloudflare sees both when you use the browser under these addresses. To keep them from it, use the browser only at the home address, and the apps elsewhere. Signing in on a new device opens the browser too.

{server} tells Cloudflare to keep no copies of files, previews and pages with anything of yours, and not to change them. Whether it does as told is up to Cloudflare. If a file may be read by nobody, not even by them, send it from device to device.

## What happens behind it

Cloudflare passes on ordinary requests and WebSockets, and nothing else. A device asks for a WebSocket first and keeps one open to be reached. Apps from before this keep using their own kind of connection, which **doesn't pass Cloudflare**. Update {app} on every computer before you move the address. Phones don't keep such a connection, so older phone apps go on working.

## Limits

- Cloudflare refuses requests over 100 MB. {server} and its apps send big files in smaller pieces, so files can be bigger than that. Only a visitor whose browser has JavaScript turned off is held to it.
- Cloudflare gives up when an answer takes longer than about 100 seconds to begin.
- Cloudflare's terms for its free, Pro and Business plans say that serving video and other large files needs one of its paid services. Read them before you share big files this way.
- Links that lead straight to a computer, from a [separate {connect} server](own-connect), don't work behind Cloudflare. Links from the NAS do.

## If something goes wrong

| What you see | What to do |
|---|---|
| Error 1033 | `cloudflared` isn't running or not connected. Look at the tunnel in the dashboard |
| Error 502, and the log of `cloudflared` says something about a certificate | **Origin Server Name** has to be `burrow`, and **CA Pool** `/certs/burrow.crt`. Copy the certificate again if {server} made a new one |
| "This port only accepts HTTPS. Set the proxy's forward scheme to https." | The service URL begins with `http://`. Make it `https://` |
| Everything is "not found" under one of the names | **HTTP Host Header** is set, or the name isn't the one in `BURROW_SERVE_CONNECT` |
| The website works, but a computer stays offline for your other devices | Update {app} on it. Then check WebSockets and Bot Fight Mode above |
| Too many attempts, although nobody tried | The tunnel isn't named. See [Name the tunnel in your settings](#name-the-tunnel-in-your-settings) |
