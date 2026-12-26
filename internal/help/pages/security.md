---
title: How it's protected, in depth
about: Keys, the signed device list, approval, the channel between devices, links, and what an attacker with the server would get.
for: computer, android, connect, server
words: encryption, end to end, ml-kem, kyber, post quantum, x25519, ed25519, aes gcm, threat model, zero knowledge, audit, cryptography, man in the middle, roster
related: how-it-works, approve-device, recovery-code, own-connect
---

This page is for people who want to know exactly. [How it works](how-it-works) says it in plain words.

## Keys

Each device makes one secret of 32 bytes when it signs in. Its keys come from that: Ed25519 for signatures, ML-KEM-768 and X25519 for agreeing on keys. The device's ID is a hash of its public keys. The secret never leaves the device. On Android it's sealed with the phone's own key store.

## The device list

The list is a chain of signed entries: start, add, remove, invite, recover, void. Each entry names the hash of the one before. Every device checks the whole chain by itself and remembers its length and its end. That's why the server can't:

- add a device, because it has no key on the list
- leave out or change an entry, because the hashes wouldn't fit
- show an older list to a device that has seen a newer one

Computers and phones can sign additions and removals. A NAS can't. When two devices talk and one has a shorter list, it's brought up to date from the other before anything else goes through. If two lists contradict each other, the devices stop talking to each other and say so.

## Approval

With a server that is your own NAS there are no digits: signing in and choosing **Add this device** is enough. That NAS is one of your devices and has your files anyway, so it signs the new device in itself. It does mean that whoever gets into your Google account, or knows your password and has your second step, can add a device. On any other server the digits stay.

The new device first commits to a random number, the approving device sends its own, then the new device reveals the first. Both work out six digits from these numbers, the keys, and the end of the list each of them sees. Someone in the middle who swaps a key gets the same digits with a chance of one in a million, and has one try for each time you go through it. After three wrong entries the request is turned down.

The last question on the new device, whether the other one says **Approved** with the same digits, closes the way back: only you can see both screens.

## Codes

- A **join code** (`BJ-…`) is the secret of a one-time key that's signed into the list as an invite.
- A **recovery code** (`BR-…`) is the secret of the recovery key.

Both also vouch for the list: they sign the account, its first device and their own place in the list when they're made. So a device that has nothing but a code can tell the real list from a made-up one. A removal made after the code can still be hidden from it. That's why a recovered device [asks you about every device](lost-devices) and shares nothing before you answer.

## Between two devices

Keys are agreed with ML-KEM-768 and X25519 together, so someone who records the traffic today would have to break both, also with a large quantum computer later. The data is encrypted with AES-256-GCM, with protection against messages being sent twice. It's the same on all three ways: the same network, direct, and through the server.

Signatures use Ed25519, which isn't safe against quantum computers. They can't be attacked after the fact, so this can be changed when it's needed.

## What the server stores

- the ID that Google or Apple gives you, your email address, and when the account was made
- on a server with [usernames and passwords](password): the username and a bcrypt hash of the password. For an invitation or a new password, a hash of its key, until it's used or for a day
- the signed list, with public keys, kinds of devices and times
- device names and home addresses, sealed with a key that only your devices have. It's replaced when a device is removed
- when each device was last on, and how many bytes were passed along for each month
- requests to join, with the internet address they came from, for up to an hour
- with a plan, the customer number at the payment company

It keeps no log of requests, and never file names, paths or contents.

## Links

On a server of your own, a link to a file on any device has the server's address, and the file passes through the server, which can read it. The device still decides at each request whether the file may be shared. A server run by someone else can't be set up to do this. The rest of this section is about those.

A visitor's TLS connection goes through the server unopened to the device, which has its own certificate for its random name. The part of a link after the `#` stays in the browser, so the server doesn't learn which file it's for.

The limit: whoever controls the domain could get a certificate for that name and stand in for the device. It would leave a permanent entry in the public certificate logs.

## If someone took over the server

They'd get the list above and could stop devices from finding each other from outside. For links they'd have the one possibility described above. They wouldn't get files, file names or device names, and couldn't add a device.

They could read a password while someone types it on the server's page, as with any website. That gets them no further than what a stolen password can do, below.

## If your server is your own NAS

When [{server} is your server](burrow-connect), one thing is different: the NAS is itself a device on your account, and can let others in. So whoever controls it, or has its state folder, can reach what you share from your computers. The rest stays true: every change to the list is signed, devices check all of it, and nobody can roll it back unseen. A password for the web UI opens the NAS from the internet and can approve devices. That's why it has [two-factor sign-in](burrow-users#two-factor-sign-in), and asks for the password again before it adds a device.

## If someone has your password

A stolen password, or a stolen Google or Apple account, lets someone sign in as you, but not onto [the device list](#the-device-list). So there are no files, file names or device names for them. They can:

- see on [the account page](account-page) how many devices you have, what kind, and when they were on
- ask to be approved, which your devices show until you turn it down
- start the device list over, but only if no computer or phone on it was on in the last day. Your devices then stop, and theirs is alone on the new list, without your files
- change the password, or delete the account from the server

On your own server, [a new password](own-logins#set-a-new-password-for-someone) shuts them out: it ends other browsers' sign-ins and those of devices that aren't on the list yet.

## AI keys

A [key](ai-access) is stored only as a hash. It works for the folders and tools you chose, on the device it was made on, and through that one for reading on others. Every use is written down there.

## On your own computer

The app's window talks to a program on the same computer. It only listens on the computer itself, checks every request for a session, and refuses other web pages. Someone who is signed in to your computer as you can use {app} as you. So lock your screen.

## Report a problem

If you found a hole, write to the contact on the **Security** page of the website, and give them time to fix it before you publish it.
