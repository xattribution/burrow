---
title: The server in your Tailscale network
about: One button makes your {server} a machine of its own in your Tailscale network. Then you open it from anywhere without a port forward or a proxy, and your devices take that way by themselves.
for: server, computer, android
words: tailscale, tailnet, ts.net, vpn, wireguard, tsnet, magicdns, https certificates, auth key, tskey, funnel, private network, no port forward, without cloudflare, without domain, BURROW_TAILSCALE_KEY, node key expired, machine removed, headscale
related: burrow-connect, burrow-devices, devices, trouble-reach
---

[Tailscale](https://tailscale.com) is a private network between your own machines. {server} can join it by itself. The NAS doesn't need Tailscale for that, and nothing else on the NAS becomes reachable through it.

It is off until you turn it on. It needs a {server} that is also [the server for your devices](burrow-connect), and only admins see it.

## Connect it

1. Open **Settings**, **Tailscale** and choose **Connect**.
2. Tailscale's own page opens. If it doesn't, choose **Open Tailscale**. Sign in there and allow the machine.
3. Go back. The page shows the address, such as `netspline.tail1234.ts.net`, and **Copy**.

Open that address on any machine in your network and sign in as always. Being in the network doesn't sign anyone in.

For a browser, Tailscale has to give out certificates. If it doesn't yet, the page says **On for your devices**. Choose **Open Tailscale**, turn on **MagicDNS** and **HTTPS Certificates** there, and the address appears by itself. Names with a certificate are in a public list, so choose one that says nothing about you.

| What it says | What it means |
|---|---|
| **Not connected** | It was never connected, or it was removed, or Tailscale refused the key it was given |
| **Connecting** | It waits for Tailscale. Without internet it keeps trying, and everything else on the server works |
| **Waiting for you to sign in to Tailscale** | Go on at Tailscale's page. After 15 minutes it gives up |
| **Waiting for approval in Tailscale** | Your network only takes machines an admin approved. Do that in Tailscale. It waits as long as that takes |
| **Getting a certificate** | This takes about half a minute. If it fails, it says why and tries again |
| **On for your devices** | Devices use it. Browsers need the two switches above |
| **Tailscale signs this server out on …** | [Turn that off](#before-tailscale-signs-it-out), or the address stops working then |
| **Tailscale signed this server out on …** | That day has come. Open the server at another address and choose **Connect** |
| **No longer in your Tailscale network** | Someone removed the machine there. Choose **Connect** |
| **Off** | It is turned off and uses no memory. **Turn on** needs no new sign-in |

## Before Tailscale signs it out

Tailscale signs every machine out after a while, usually 180 days, and then nobody gets in at its address any more. Choose **Open in Tailscale**, open the menu of the machine there and choose **Disable key expiry**: the line on this page goes away by itself.

If you leave it on, admins are told 30 days, 7 days and 1 day before, on the page, as a notification if they turned those on, and by [email](server-signin#email) if that is set up. Each time it says which other addresses the server still opens at. **If there is none, turn it off now.**

## What you get

- **Your devices** learn the address and take it when it is the best way. They show **Tailscale** beside the server. At home they stay on the home network.
- **The browser** has the whole app at the address, and an app can use it under **Use my own server**.
- **Google and Apple** work there too, if they work at the server's usual address. The browser goes there for a moment and comes back.
- **AIs** that run on a machine in your network connect at that address. Claude and ChatGPT in the browser can't reach it.
- **Links** keep the address for everyone, wherever you make them.

If the NAS has Tailscale of its own and your devices reach {server} through it already, they keep that way, because it is a little quicker.

## A server with no public address

You can do without a domain and a proxy. Put the Tailscale address into the container's settings:

```
BURROW_SERVE_CONNECT: https://netspline.tail1234.ts.net
```

You find the part after the first dot in Tailscale under **DNS**. Then connect as above, from the address at home. If Tailscale gave the server another name, the page says which one to write there. What is different then:

- Links open only in your Tailscale network, and say so. People outside can't use them.
- Every phone and computer needs Tailscale when it is away from home.
- Google lets people sign in at such an address, as far as its rules say. Add the redirect address from **Settings**, **Signing in** to your client.

## Without a click

Make a key in Tailscale under **Settings**, **Keys**, and put it into the container's settings:

```
BURROW_TAILSCALE_KEY: tskey-auth-…
```

The server connects when it starts. It needs the key once, so take the line out afterwards. If someone chose **Turn off**, it stays off. **Connect** always opens Tailscale's page and leaves the key aside.

## Turn it off

**Turn off** stops it and keeps the key, so **Turn on** is enough later. **Remove from Tailscale** takes the machine off your list there and deletes the key. If you have the page open at the Tailscale address, it asks first (**Turn off Tailscale?**, **Remove from Tailscale?**), since that address stops working.

## What happens behind it

Tailscale's own program library runs inside {server}, without rights on the NAS: no network interface, no `/dev/net/tun`. Tailscale learns the machine's name, its addresses and when it is online, as from any other machine. It doesn't see your files, and {server} sends it no logs. Its Funnel, which would open the machine to the internet, is never turned on.

Two ports answer in the network. 443 is the address for browsers, with Tailscale's certificate. 47824 is for your devices, which insist on the server's own certificate as they do everywhere. If you rename the machine in Tailscale, the server takes the new name for its address and for links it has there; links made before stop working.

The machine's key is in `tailscale` in the state folder, for the server's user only. It isn't in what `burrow backup` writes.

## If something goes wrong

| Message | What to do |
|---|---|
| Tailscale doesn't answer. This server keeps trying. | The server has no way to the internet, or a firewall is in between |
| Tailscale refused this server: … | The key in `BURROW_TAILSCALE_KEY` is wrong, used up or too old. Choose **Connect** and sign in, or make a new one and start the container again |
| Tailscale has no certificate for this server yet: … | It tries again every ten minutes |
| Tailscale itself can't be reached right now. Devices that are connected stay connected. | Nothing to do. It connects again by itself |
| Tailscale didn't answer, so … is still on its list. Delete it there. | Choose **Open Tailscale** and delete the machine |
| Tailscale didn't start: another server uses this state folder | Two containers have the same state folder. Stop one, and this one connects by itself |
| Tailscale didn't start: … | Check that the state folder can be written to and isn't full |
| BURROW_SERVE_CONNECT in the container's settings says …. Change it to …. | Do that and start the container again. Devices that signed in at the old name have to sign in again, so it is better to keep the name |
| this server has another name | The address leads here, but with a name the server doesn't have. Use the one in Settings |
| Opens only in your Tailscale network. | The link has the Tailscale address. For people outside, give the server [a public address](burrow#open-it-to-the-internet) |
