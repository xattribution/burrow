---
title: Pair the phone with a self-hosted server
about: Connect the phone straight to one {server} server with a QR code, without an account.
for: android, server
words: pair phone, pairing code, self hosted app, burrow app, scan qr settings, unpair, home and away address, tethersys, reach from anywhere
related: phone-files, phone-sync, start-android
---

This is for people who run {server} by themselves and use it without an account, with the Burrow app. The {app} app takes the same code under [Scan a code](phone-app#sign-in). If your server is on your {app} account, you don't need it: [sign in](start-android).

## Pair it

1. On a computer, open {server}, go to **Settings**, find **Phones** and choose **Pair a phone**. It shows a code.
2. On the phone, open the app. The screen is called **Pair with Burrow** and says the same: On a computer, open Burrow, go to Settings, find Phones and choose Pair a phone. Then scan the code it shows.
3. Tap **Scan the code** and point the camera at it. It says: Point the camera at the code in Burrow's Settings, under Phones. If you can't scan, tap **Paste a pairing link**. Then it says: Paste the link shown under "Can't scan?" in Burrow.

   ![The screen Pair with Burrow, with the buttons Scan the code and Paste a pairing link](phone-pair)

4. Check the addresses under **This phone will reach your Burrow at:**, choose a **Name for this phone**, and tap **Pair**. If it's the wrong server, tap **Use a different code**.

   ![The addresses of the server, the name of the phone, and the button Pair](phone-paired)

The phone acts as the person who made the code, with the same folders and rights. **Settings** says **Signed in as** and the name.

## More than one server

In **Settings**, under **Connections**, tap **Add**. The window **Add a connection** takes another Burrow, an SMB share, or a folder from an app.

- **Burrow**: tap **Scan the code**, or **Paste link** into the field **Pairing link**. It shows "Reaches it at" with the addresses. **Cancel scanning** closes the camera. Then tap **Pair**.
- **SMB share**: type the address, the share, **User name** and **Password**. **Start in folder** opens a folder in it instead of the top.

If you're an admin on your own server, **Link to my NAS** in a connection's menu hands it to your server too, so you see it in the browser as well.

## At home and away

**Settings** says how the phone is connected and shows the addresses: **At home**, **Away**, and **Anywhere: tethersys** if your server offers that.

- **Automatic** uses the home address on Wi-Fi and the public one elsewhere. Trying the home address on someone else's Wi-Fi is safe: nothing reusable is sent, and only your Burrow can answer.
- **Home only** and **Away only** are for finding out what's wrong.

**Recently deleted on Burrow** has the files you deleted, with a button to restore each. If it's empty, it says: Nothing you deleted in the last 30 days.

## Take the phone off

In **Settings**, next to **Remove this phone from Burrow**, tap **Remove**. It deletes this phone's key and stops all syncing. Files stay where they are. It asks **Remove this phone?** and says that it will no longer reach Burrow, and folder syncing stops. Nothing is deleted. You can pair it again later.

You can also remove a phone on the server, under **Settings**, **Phones**. Do that if you've lost it.

## What happens behind it

The code holds a secret that works once. The phone and the server use it to agree on keys. Everything between this phone and Burrow is end-to-end encrypted with post-quantum keys. A reverse proxy in between only sees scrambled data.

In the app's words: End-to-end encrypted: keys from ML-KEM-768 and X25519 (post-quantum hybrid) plus a secret from pairing, AES-256-GCM for every request. A reverse proxy sees only scrambled data.

## If something goes wrong

| What you see | What to do |
|---|---|
| That isn't a pairing code. | Scan the code under **Phones**, not one of a shared link |
| this pairing code is wrong, expired or already used | Make a new code on the server. One works once and for ten minutes |
| **Already paired** | The window says: This phone is paired with burrow.example.com. To pair it with a different Burrow, remove it here first, then scan the code again. |
| Burrow doesn't know an address your phone can use. Set the public address, or the home address for phones, in Settings. | Do that on the server, then make a new code |
| this device isn't paired | The phone was removed on the server. Pair it again |
| the two devices' clocks are more than five minutes apart; set the time on both | Turn on automatic time on both |
| too many pairing codes open; close one or wait ten minutes | Close the windows with other codes |
| this account is turned off | The admin turned off the user the phone was paired for |
| reach from anywhere is off on this Burrow | Turn it on in the server's settings, or use the public address |
