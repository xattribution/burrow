---
title: Your devices and how they're connected
about: See every device on your account, whether it's on, and which way the data takes.
for: computer, android
words: device list, online, offline, same network, direct, relay, connection type, lan, status, last seen, slow, connected through
related: trouble-reach, remove-device, how-it-works
---

Open **Devices**. Your own device is at the top, the others are below it with a line that shows the connection. Choose one to see more.

![The devices as a tree, with the details of a NAS: its kind, its connection, its folders](devices-list)

## What the connection means

| Words | What it means |
|---|---|
| **Same network** | Straight across your own network. The fastest way |
| **Direct** | Straight between the two devices, over the internet |
| **Through {connect}** | No direct way was found, so the server passes the data along. It's sealed on one device and opened on the other. It's slower, and it counts toward [the data limit](plan) |
| **On** | The device is on. The way there is chosen when you open something on it |
| **On, but out of reach from here** | It's connected to the server, but no connection from here got through |
| **Offline since** a time | The device is off, asleep, or has no internet |

{app} picks the best way by itself and switches when a better one appears. There is nothing to set.

On a phone the words are **Connected on this network**, **Connected over the internet**, **Online**, and when it was last seen.

![The list of devices on a phone](phone-devices)

## What you can do with a device

- **Show its files** opens its folders.
- **Recently deleted** has the files [deleted there](recently-deleted) in the last 30 days. It's only shown for computers and NAS devices that can be reached.
- **Rename** changes the name of the device in front of you. You can't rename another one from here.
- **Remove from account** [takes it off](remove-device).

**Can add devices** says who may let others in. Computers and phones can. For a NAS the phone says **It can't add or remove devices.**

## What happens behind it

Each device tells the server that it's on, and leaves its name and home addresses there, sealed so that only your devices can read them. When you open something, your device tries the home address first, then a direct connection, and the server as the last way. All three carry the same sealed data.

## Limits

- A phone shows files of others, but its own files can't be opened from your other devices.
- If the server can't be reached, devices on the same network still find each other. The others don't.
