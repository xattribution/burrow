---
title: Your devices and how they're connected
about: See every device on your account, whether it's on, and which way the data takes.
for: computer, android
words: device list, online, offline, same network, home network, tailscale, vpn, wireguard, cloudflare, fastest route, speed, direct, relay, connection type, lan, status, last seen, slow, connected through
related: trouble-reach, remove-device, how-it-works
---

Open **Devices**. Your own device is at the top, the others are below it with a line that shows the connection. Choose one to see more.

![The devices as a tree, with the details of a NAS: its kind, its connection, its folders](devices-list)

## What the connection means

| Words | What it means |
|---|---|
| **Home network** | Straight across your own network. The fastest way |
| **Tailscale** or **VPN** | Straight between the two devices, through a VPN that both are in |
| **Direct** | Straight between the two devices, over the internet |
| **Through {connect}**, or the name of your own server | No direct way was found, so the server passes the data along. It's sealed on one device and opened on the other. It's slower, and it counts toward [the data limit](plan) |
| **Cloudflare** | The same, with a server that is behind Cloudflare |
| **On** | The device is on. The way there isn't known yet. A phone says only this: it has no files for others, so nothing looks for a way to it |
| **On, but out of reach from here** | It's connected to the server, but no connection from here got through |
| **Offline since** a time | The device is off, asleep, or has no internet |

{app} picks the best way by itself, in the order of the table. There is nothing to set. It looks again when a network comes or goes, and about each minute while you use a device that isn't on the home network. A file that is under way goes on over the new way. A VPN that turns out slower than the server isn't used, because some VPNs lead through a slow server of their own. While you use the device it is tried again after a while.

The list of folders on the left has the same in a word: **Home**, **Tailscale**, **VPN**, **Direct**, **Via server**, **Cloudflare**.

## In the browser

A browser that shows {app} from your server gets everything from there, so it says how the browser reaches the server. With **Cloudflare**, all you open passes Cloudflare, also when the device with the file is in the next room. If the server itself reaches a device another way, its details have one more line, like **From Attic NAS**, with that way.

The apps can move to a better way and a browser can't: it stays at the address you typed. [At home you can shorten that](burrow-connect#the-browser-at-home).

![The list of devices on a phone](phone-devices)

## What you can do with a device

- **Show its files** opens its folders.
- **Recently deleted** has the files [deleted there](recently-deleted) in the last 30 days. It's only shown for computers and NAS devices that can be reached.
- **Rename** changes the name of the device in front of you. You can't rename another one from here.
- **Remove from account** [takes it off](remove-device).

**Can add devices** says who may let others in. Computers and phones can. For a NAS the phone says **It can't add or remove devices.**

## What happens behind it

Each device tells the server that it's on, and leaves its name and its addresses at home and in a VPN there, sealed so that only your devices can read them. Your device tries all of them at once and takes the one on the home network, even if it answers a moment later. Only the device with the right key counts as an answer, so a stranger's network learns nothing. Whichever way it is, it carries the same sealed data.

## Limits

- A phone shows files of others, but its own files can't be opened from your other devices. So it isn't in **Files**, and an address that leads there says **… shares no folders**. **Show device** goes to its details.
- If the server can't be reached, devices on the same network still find each other. The others don't.
