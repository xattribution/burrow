# Reaching it from outside

At home, you can open Netspline in a browser at `https://<address of the server>:47823`. The apps, links for other people and anything away from home need an address with a public certificate. You can start with Tailscale and add a domain later.

| Way | Who can use it | What you need |
|---|---|---|
| [Tailscale](#tailscale) | You, on your own devices | A free Tailscale account, and Tailscale on each device |
| [Own domain and reverse proxy](#own-domain-and-reverse-proxy) | You, and anyone you send a link to | A domain, and a port forwarded on your router |
| [Cloudflare Tunnel](#cloudflare-tunnel) | You, and anyone you send a link to | A domain that uses Cloudflare |

## Two ports

| Port | What it is for | Open to the internet? |
|---|---|---|
| 47823 | Everything, at home | No |
| 47824 | Links, the connections of your devices, and the app at the address you set | Yes, through a proxy or tunnel |

Both ports accept only HTTPS with TLS 1.3. If someone reaches port 47824 under any other name, they get only links and paired phones, unless you allow more in **Settings**, **Addresses**, **Also open from outside**.

## Tailscale

[Tailscale](https://tailscale.com) is a private network between your own devices, and you don't have to open anything on your router for it. Netspline joins the network itself, so you don't need the Tailscale app on the NAS.

1. Make an account at Tailscale, and install Tailscale on your computers and phone.
2. In Tailscale's admin console, open **DNS**. Turn on **MagicDNS** and **HTTPS Certificates**, and note your network's name, such as `tail1234.ts.net`.
3. Give Netspline the address `https://netspline.tail1234.ts.net`, with your network's name in it.
   - On TrueNAS, or if you pasted the file somewhere else, edit the app. Remove the `# ` in front of `BURROW_SERVE_CONNECT`, put the address there and save.
   - If you used the install script, run this:
     ```bash
     curl -fsSL https://raw.githubusercontent.com/xattribution/netspline/main/install.sh \
       | sudo bash -s -- address https://netspline.tail1234.ts.net
     ```
4. Open Netspline at its address at home. Choose **Settings**, **Tailscale**, **Connect**, and allow the machine on Tailscale's page.
5. Netspline then shows the address, which you can open on any device that has Tailscale.
6. In Tailscale, open the menu of the new machine and choose **Disable key expiry**. Otherwise the server is signed out after some months, usually six.

Your links then open only on devices in your Tailscale network. If other people should open them, use one of the other two ways.

If Tailscale gives the server a different name, **Settings** tells you which address to write instead. If you want the server to join without step 4, use `BURROW_TAILSCALE_KEY` from the [settings](settings.md). The manual has [a page about Tailscale](../internal/help/pages/tailscale.md) that explains every message.

## Own domain and reverse proxy

These steps are for Nginx Proxy Manager. With another proxy, pass everything on to port 47824 over HTTPS, allow WebSockets, and turn off buffering and the limit on upload size.

1. Point a name such as `netspline.example.com` to your home, and forward port 443 on your router to the proxy.
2. In the proxy, add a **Proxy Host** for the name with the scheme `https`, the server's address and port `47824`. Turn on **Websockets Support** and **Block Common Exploits**.
3. Under **SSL**, request a certificate. Turn on **Force SSL**, **HTTP/2** and **HSTS**.
4. Copy the server's certificate into the proxy's data folder, so that the proxy can check that it is talking to your server:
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
6. Give Netspline the address, as in step 3 [above](#tailscale). Also tell it the address of your proxy with `BURROW_TRUSTED_PROXIES: 192.168.1.5`, or with `TRUSTED_PROXIES=192.168.1.5` in `.env` if you used the install script. Without this line, Netspline takes all visitors for one, and one person's wrong passwords can lock out the others. **Settings** shows the right line once somebody has come through the proxy.
7. Open `https://netspline.example.com` and sign in. Anyone on the internet can now try to sign in there, so turn on the second step under **Settings**, **Signing in**.

### A separate name for links

If you don't want people with a link to see where you sign in, give your links a name of their own. Add a second proxy host, such as `share.example.com`, with the same lines. Then write that address into **Settings**, **Addresses**, **Address for links and for everyone outside**.

### A proxy that passes the encryption on

With a *stream* in Nginx Proxy Manager, or HAProxy in TCP mode, the visitor's encrypted connection goes through to Netspline. Netspline then needs a certificate for the name, which you set with `BURROW_TLS_CERT` and `BURROW_TLS_KEY`. It reads the files again when they change. All visitors seem to come from the proxy in this setup, so the limits count them together.

## Cloudflare Tunnel

With a tunnel, you don't have to forward a port. A program called `cloudflared` runs next to Netspline and keeps a connection to Cloudflare open.

Cloudflare can see everything that is opened in a browser or through a link, including the passwords people type there. It can't read what the apps send between your devices, because that is encrypted a second time. Cloudflare's [terms](https://www.cloudflare.com/service-specific-terms-application-services/) ask for a paid service for video and other large files.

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
4. Give Netspline the address and the proxy, as in step 6 above. The proxy is the address that `cloudflared` connects from.
5. At Cloudflare, keep **WebSockets** on and **Bot Fight Mode** off. Don't put an Access login or a "cache everything" rule on the name.

The manual has [these steps in more detail](../internal/help/pages/cloudflare-tunnel.md), with a way to test them.

## Faster away from home

When two of your devices are both away from home, their files go through your server unless the devices find a direct connection. You can help them find one by publishing UDP port 3478 (`"3478:3478/udp"` under `ports:`) and forwarding it on your router. If you don't want to open a port, choose **With a helper** under **Settings**, **Direct connections**. The helper sees the public addresses of both sides, but not the files.

At home, the apps connect to each other directly. A browser goes where the name leads. If your proxy is at home, a DNS entry in your home network that points the name to the proxy keeps that traffic inside.

## Check it from outside

```bash
docker run --rm ghcr.io/xattribution/netspline verify-public https://share.example.com
```

This checks the certificate, the encryption, what can be reached and a list of known attacks. It ends with an error if something is open that shouldn't be. It is meant for an address that you use only for links. If you add the address of a link at the end, it checks that page as well.

## Changing the address later

Change the line and start the container again. Devices that signed in at the old name keep using it, so let that name keep pointing to port 47824. You have to sign in again in the browser and connect your AIs again, and if you sign in with Google, Google needs the new redirect address.
