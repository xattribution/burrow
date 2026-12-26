# Reaching it from outside

At home, `https://<address of the server>:47823` opens Netspline in a browser. For the apps, for links that other people open, and for everything away from home, the server needs an address with a public certificate.

| Way | Good for | You need |
|---|---|---|
| [Tailscale](#tailscale) | You and your devices | A free Tailscale account, and Tailscale on each device |
| [Own domain and reverse proxy](#own-domain-and-reverse-proxy) | Links for anyone, no extra app on your devices | A domain, and a port forwarded on your router |
| [Cloudflare Tunnel](#cloudflare-tunnel) | The same without a forwarded port | A domain that uses Cloudflare |

You can start with Tailscale and add a domain later.

## Two ports

| Port | What it serves | Open to the internet? |
|---|---|---|
| 47823 | Everything, at home | No |
| 47824 | Links, the connections of your devices, and the app under the address you gave it | Yes, through a proxy or tunnel |

Both speak HTTPS only, TLS 1.3. Under any other name, port 47824 has only links and paired phones, unless you turn on more in **Settings**, **Addresses**, **Also open from outside**.

## Tailscale

[Tailscale](https://tailscale.com) is a private network between your own devices. Nothing is opened on your router. The server joins it by itself, so the NAS needs no Tailscale app.

1. Make an account at Tailscale, and install Tailscale on your computers and phone.
2. In Tailscale's admin console, open **DNS**. Turn on **MagicDNS** and **HTTPS Certificates**, and note your network's name, such as `tail1234.ts.net`.
3. Give Netspline the address `https://netspline.tail1234.ts.net`, with your name in it.
   - **TrueNAS or a pasted file:** edit the app, take the `# ` away in front of `BURROW_SERVE_CONNECT`, put the address there and save.
   - **Install script:**
     ```bash
     curl -fsSL https://raw.githubusercontent.com/xattribution/netspline/main/install.sh \
       | sudo bash -s -- address https://netspline.tail1234.ts.net
     ```
4. Open Netspline at its address at home. Choose **Settings**, **Tailscale**, **Connect**, and allow the machine on Tailscale's page.
5. The page shows the address. Open it on any device with Tailscale.
6. In Tailscale, open the menu of the new machine and choose **Disable key expiry**. Otherwise it is signed out after some months, usually six.

**Links** open only in your Tailscale network this way. For links that anyone can open, use one of the other two.

If Tailscale gives the server another name, **Settings** says which address to write instead. For a start without a click, see `BURROW_TAILSCALE_KEY` in the [settings](settings.md). The manual has [a page about Tailscale](../internal/help/pages/tailscale.md) with every message.

## Own domain and reverse proxy

These steps are for Nginx Proxy Manager. Others need the same: pass everything on to port 47824 with HTTPS, allow WebSockets, don't limit the size, don't buffer.

1. Point a name such as `netspline.example.com` to your home, and forward port 443 on your router to the proxy.
2. In the proxy, add a **Proxy Host** for the name: scheme `https`, the server's address, port `47824`. Turn on **Websockets Support** and **Block Common Exploits**.
3. Under **SSL**, request a certificate. Turn on **Force SSL**, **HTTP/2** and **HSTS**.
4. Copy the server's certificate into the proxy's data folder, so the proxy can check who it talks to:
   ```bash
   sudo docker exec $(sudo docker ps -qf name=netspline) cat /state/tls/burrow.crt > burrow.crt
   ```
5. Under **Advanced**, paste:
   ```nginx
   client_max_body_size 0;
   proxy_request_buffering off;
   proxy_read_timeout 3600s;
   proxy_ssl_verify on;
   proxy_ssl_trusted_certificate /data/burrow.crt;
   proxy_ssl_name burrow;
   proxy_ssl_server_name on;
   proxy_ssl_protocols TLSv1.3;
   ```
6. Give Netspline the address, as in step 3 [above](#tailscale), and tell it which machine the proxy is: `BURROW_TRUSTED_PROXIES: 192.168.1.5`, or `TRUSTED_PROXIES=192.168.1.5` in `.env` with the install script. Without it, all visitors count as one, and one person's wrong passwords can lock out the others. **Settings** shows the right line once somebody has come through the proxy.
7. Open `https://netspline.example.com` and sign in. Turn on the second step under **Settings**, **Signing in**: this address takes sign-ins from the internet.

**Links under a name of their own.** Add a second proxy host, such as `share.example.com`, with the same lines, and write that address into **Settings**, **Addresses**, **Address for links and for everyone outside**. People who get a link then don't see where you sign in.

**A proxy that doesn't open the encryption.** With a *stream* in Nginx Proxy Manager, or HAProxy in TCP mode, the visitor's encryption ends at Netspline itself. Give Netspline a certificate for the name with `BURROW_TLS_CERT` and `BURROW_TLS_KEY`. It reads the files again when they change. All visitors then seem to come from the proxy, so the limits count them together.

## Cloudflare Tunnel

`cloudflared` runs next to Netspline and keeps a connection to Cloudflare open.

**What Cloudflare can see:** everything opened in a browser or through a link, and the passwords typed there. What the apps send between your devices is encrypted once more and stays unreadable. Its [terms](https://www.cloudflare.com/service-specific-terms-application-services/) ask for a paid service for video and other large files.

1. In the Cloudflare dashboard, open **Networking**, **Tunnels**, **Create a tunnel**, and copy the token.
2. Put the server's certificate (step 4 above) into a folder for `cloudflared` and run it:
   ```yaml
   services:
     cloudflared:
       image: cloudflare/cloudflared:latest
       restart: unless-stopped
       command: tunnel --no-autoupdate run
       environment:
         TUNNEL_TOKEN: <your token>
       volumes:
         - /mnt/tank/apps/cloudflared:/certs:ro
   ```
3. In the tunnel, choose **Routes**, **Add route**, **Published application**. Enter the name and the service URL `https://<address of the server>:47824`. Set **Origin Server Name** to `burrow` and **CA Pool** to `/certs/burrow.crt`. Leave **HTTP Host Header** empty.
4. Give Netspline the address and name the proxy, as in step 6 above. Here the proxy is the address `cloudflared` comes from.
5. At Cloudflare, keep **WebSockets** on and **Bot Fight Mode** off. Put no Access login and no "cache everything" rule on the name.

The manual has [these steps in more detail](../internal/help/pages/cloudflare-tunnel.md), with a way to test them.

## Faster away from home

Two devices that are both away from home send their files through your server unless they find a direct way. To help them, publish UDP port 3478 (`"3478:3478/udp"` under `ports:`) and forward it on your router. If you would rather open nothing, choose **With a helper** under **Settings**, **Direct connections**. The helper sees the public addresses of both sides, never files.

At home the apps find the short way by themselves. A browser goes where the name leads. If your proxy is at home, a DNS entry in your home network that points the name to the proxy keeps that traffic inside.

## Check it from outside

```bash
docker run --rm ghcr.io/xattribution/netspline verify-public https://share.example.com
```

It checks the certificate, the encryption, what can be reached and a list of known attacks, and ends with an error if something is open that shouldn't be. It is meant for an address that serves links only. With a link's address as a second word it checks that page as well.

## Another address later

Change the line and start the container again. Devices that signed in at the old name go on there, so let it keep leading to port 47824. In the browser you sign in once more, Google needs the new redirect address, and AIs have to be connected again.
