---
title: Links
about: When a link doesn't open for the other person, or can't be made. Check these in order.
for: computer, android
words: link not working, link won't open, qr code doesn't work, page not found, recipient can't open, link offline, certificate error, link doesn't open, link doesn't work, link expired
related: make-link, manage-links, open-link, trouble-reach
---

## The other person can't open it

1. **Is the device with the file on?** The page says "is off or asleep" if it isn't. Wake it, and keep {app} running there.
2. **Did they get the whole address?** The part after the `#` belongs to it. Some mail programs cut it off. Send the link again, or show the QR code.
3. **Does the link still work?** Look under [Links](manage-links). If it's under **Off**, it says why.
4. **Is the address one that others can reach?** If {app} says **This link only opens on your own network.**, others can't open it. See below.
5. **Is there a password?** Send it again, another way than the link.

Try it yourself on a phone with Wi-Fi turned off. That's what the other person sees.

## The link only opens at home, or on this device

Links for people outside need a server that has a domain for links. The public one does. If you use [your own Connect server](own-connect), `BURROW_CONNECT_LINKS_DOMAIN` has to be set, and the server can't be behind an HTTP proxy.

If the server is set up for links and the message says that the link opens only on the device itself, that device has lost its connection to {connect}. Check its internet, then open the link's page again.

Right after a device makes its first link, it can take a minute until the link opens: the device gets its certificate then.

## Messages in the app

| What you see | What to do |
|---|---|
| **Check your links.** | A device you removed had made links to files on this one, and they still work. Choose **Show links** and turn off the ones you don't want. Then choose **Done** |
| Studio PC didn't answer. Links are made on the device that has the file. | Wake that device, then try again |
| This link only opens on your own network. | See above |
| This link only opens on Studio PC itself. It has no address other people can reach right now. | See above |
| **The visits couldn't be read.** | The device didn't answer. The link itself may work |

What the other person's messages mean is on [What the person you sent a link to sees](open-link#if-something-goes-wrong).

## Links stopped working all at once

- The device was signed out, removed or replaced. Links belong to a device. Make new ones on it.
- [The plan](plan) ended. Links come through the server and need one.
- You stopped sharing the folder. That turns its links off. Share it again under the same name, then choose **Turn on again** for each link.
