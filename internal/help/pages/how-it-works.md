---
title: How it works
about: Where your files are, how your devices find and trust each other, and what the server in the middle can and can't see. In plain words.
for: computer, android, connect
words: privacy, is it safe, who can see my files, encryption, cloud, where are my files stored, explain, peer to peer, server access, architecture, see my files, read my files, hackers, hacked, data leak
related: security, devices, approve-device, glossary
---

## Your files stay where they are

{app} doesn't move your files and doesn't upload them to a cloud. A shared folder is the folder on your disk. When another device opens a file, it comes straight from there.

That has three consequences:

- A file can only be opened while its device is on.
- There's nothing to pay for storage, and no limit on it.
- **It isn't a backup.** If a disk breaks, what was only on it is gone.

## The way between two devices

Your devices know each other's addresses and take the best way that works:

1. **The home network.** Nothing leaves your house.
2. **A VPN** such as Tailscale, if both devices are in it.
3. **Direct.** Over the internet, from one device to the other.
4. **Through {connect}.** If routers or firewalls are in the way, the server passes the data along.

You see which one is used under [Devices](devices). Whichever it is, one device locks the data and the other one opens it, with keys that only the two have. The server handles something it can't read, like a mail carrier with a sealed box.

## Who is allowed in

Your account has a list of devices. That list isn't the server's: your devices sign it. Each new line on it needs the signature of a device that's already there.

So signing in isn't enough, whether with Google, Apple, or a username and password. It tells the server which account you mean. Whether the new device may come in is up to you, by one of these:

- You [approve it with six digits](approve-device) on a device you have.
- You give it a [join code](join-code) that one of your devices made.
- You use your [recovery code](recovery-code).

The server keeps a copy of the list and hands it out. If it tried to add a device, or showed an old list, your devices would notice and stop.

## What the server can see

| It sees | It can't see |
|---|---|
| Your email address or username | Your files, and what's in them |
| How many devices you have, and what kind | Names of files and folders |
| Their public keys, and when they were last on | The names of your devices, and their addresses at home |
| Their internet address while they're connected | What you search for |
| How much data it passed along this month | Your recovery code and join codes |
| Your plan, if there is one | Your password at Google or Apple |

If you sign in with [a username and password](password), the server checks the password itself. It keeps only a one-way hash of it.

## Links are a little different

A [link](make-link) has to open in any browser, so it uses the encryption all websites use. It also ends on your device, and the server passes it on unopened. But the address in the link belongs to whoever runs the server. In theory they could pretend to be your device. That would leave a public record, and it's not possible between your own devices.

## When the server is down or gone

Devices on the same network go on working. Away from home they can't find each other until it's back, and links don't open. Your files are where they always were.

You can also [run the server yourself](own-connect).

## What nobody can protect you from

- Someone who uses a device of yours that isn't locked
- Someone who has a join code you haven't used yet, or your recovery code and your sign-in
- Someone you sent a link to. Add a password and an end if it matters

[How it's protected, in depth](security) has the technical side.
