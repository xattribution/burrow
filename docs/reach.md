# Open Netspline away from home

At home, you can open Netspline in a browser at `https://<address of the server>:47823`. To use the apps, send links to other people or open your files when you are out, you need an address with a certificate that browsers accept without a warning. If you aren't sure which way to choose, start with Tailscale. You can add a domain later.

| Way | Who can use it | What you need |
|---|---|---|
| [Tailscale](#tailscale) | You, on your own devices | A free Tailscale account, and Tailscale on each device |
| [Own domain and reverse proxy](#own-domain-and-reverse-proxy) | You, and anyone you send a link to | A domain, and a port forwarded on your router |
| [Cloudflare Tunnel](#cloudflare-tunnel) | You, and anyone you send a link to | A domain that uses Cloudflare |

## Tailscale

[Tailscale](https://tailscale.com) is a private network between your own devices, and you don't have to open anything on your router for it. Netspline joins the network itself, so you don't need the Tailscale app on the NAS.

1. Make an account at Tailscale, and install Tailscale on your computers and phone.
2. In Tailscale's admin console, open **DNS**. Turn on **MagicDNS** and **HTTPS Certificates**, and note your network's name, such as `tail1234.ts.net`.
3. Give Netspline the address `https://netspline.tail1234.ts.net`, with your network's name in it.
   - On TrueNAS, open **Apps**, choose **netspline** and then **Edit**. In Portainer or another tool, edit the file you pasted. Find the line with `BURROW_SERVE_CONNECT`, delete the `# ` in front of it and put in your address, so that it looks like this. Then save.
     ```yaml
           BURROW_SERVE_CONNECT: https://netspline.tail1234.ts.net
     ```
   - If you used the install script, run this:
     ```bash
     curl -fsSL https://raw.githubusercontent.com/xattribution/netspline/main/install.sh \
       | sudo bash -s -- address https://netspline.tail1234.ts.net
     ```
4. Open Netspline at its address at home. Choose **Settings**, **Tailscale**, **Connect**, and a page of Tailscale opens. Sign in there and allow your server to join your network.
5. Netspline then shows the address, which you can open on any device that has Tailscale.
6. In Tailscale, open the menu of the new machine and choose **Disable key expiry**. Otherwise the server is signed out after some months, usually six.

Your links then open only on devices in your Tailscale network. If other people should open them, use one of the other two ways.

If Tailscale gives the server a different name, **Settings** tells you which address to write instead. The manual has [a page about Tailscale](../internal/help/pages/tailscale.md) that explains every message.

## Two ports

Netspline answers on two ports, which are numbered entrances to the server. Only 47824 should be open to the internet, and Tailscale needs neither of them open.

| Port | What it is for | Open to the internet? |
|---|---|---|
| 47823 | Everything, at home | No |
| 47824 | Links, the connections of your devices, and the app at the address you set | Yes, through a proxy or tunnel |

Both ports accept only HTTPS with TLS 1.3. Under any other name than the address you set, port 47824 serves only links and paired phones, unless you allow more in **Settings**, **Addresses**, **Also open from outside**.

## Own domain and reverse proxy

A reverse proxy is a program that takes visitors from the internet and passes them on to the right server at home. This way is meant for people who already run one, and Tailscale is much less work if you don't. The steps are for Nginx Proxy Manager. With another proxy, pass everything on to port 47824 over HTTPS, allow WebSockets, and turn off buffering and the limit on upload size.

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
6. Give Netspline the address, as in step 3 [above](#tailscale). Also tell it the address of your proxy with `BURROW_TRUSTED_PROXIES: 192.168.1.5`, or with `TRUSTED_PROXIES=192.168.1.5` in `.env` if you used the install script. Without this line, all visitors look like the same person to Netspline, so someone who types wrong passwords can lock out everyone else. After the first visit through the proxy, **Settings** shows the exact line to use.
7. Open `https://netspline.example.com` and sign in. Anyone on the internet can now try to sign in there, so set up an authenticator app under **Settings**, **Signing in**, **Second step**.

### A separate name for links

If you don't want people with a link to see where you sign in, use a separate name for links. Add a second proxy host, such as `share.example.com`, with the same lines. Then enter that address under **Settings**, **Addresses**, **Address for links and for everyone outside**.

### A proxy that doesn't decrypt the connection

With a *stream* in Nginx Proxy Manager, or HAProxy in TCP mode, the visitor's encrypted connection goes through to Netspline. Netspline then needs a certificate for the name, which you set with `BURROW_TLS_CERT` and `BURROW_TLS_KEY`. It reads the files again when they change. In this setup all visitors seem to come from the proxy, so the limits on wrong passwords count them together.

## Cloudflare Tunnel

With a tunnel, you don't have to forward a port. A program called `cloudflared` runs next to Netspline and keeps a connection to Cloudflare open.

Cloudflare can see everything that is opened in a browser or through a link, including the passwords people type there. It can't read what the apps send between your devices, because that is encrypted a second time. Cloudflare's [terms](https://www.cloudflare.com/service-specific-terms-application-services/) say that you need one of its paid services to send video and other large files through it.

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
5. At Cloudflare, keep **WebSockets** on and **Bot Fight Mode** off. Don't use an Access login for this address, because the apps and people with a link can't get past it, and don't use a "cache everything" rule.

The manual has [these steps in more detail](../internal/help/pages/cloudflare-tunnel.md), with a way to test them.

## Direct connections away from home

When two of your devices are both away from home, their files go through your server unless the devices find a direct connection. You can help them find one by publishing UDP port 3478 (`"3478:3478/udp"` under `ports:`) and forwarding it on your router. If you don't want to open a port, choose **With a helper** under **Settings**, **Direct connections**. The helper sees the public addresses of both sides, but not the files.

At home, the apps connect to each other directly, but a browser uses the public address even there. If your proxy is at home too, you can add a DNS entry in your home network that points the address straight to the proxy, and the traffic then stays in your network.

## Check the address for links

If you have a separate address for links, you can test whether it is safe to have on the internet. Run this with your own address:

```bash
docker run --rm ghcr.io/xattribution/netspline verify-public https://share.example.com
```

It checks the certificate and the encryption, tries a list of known attacks, and ends with an error if something is open that shouldn't be. If you add the address of a link at the end, it checks that page as well.

## Changing the address later

Change the address in the same place where you first entered it, and restart Netspline. Devices that are already signed in still use the old address, so leave it pointing to port 47824. You have to sign in again in the browser and connect your AIs again, and if you sign in with Google, Google needs the new redirect address.
