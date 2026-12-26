---
title: Send files to your devices from other apps
about: Share a photo or a document from any app as a QR code, a link, or straight into a folder on one of your devices.
for: android
words: share sheet, send photo, qr code from phone, share from gallery, save to computer from phone, quick link, airdrop, nearby share, links on phone
related: make-link, manage-links, phone-files, open-link
---

## Show a QR code to someone next to you

1. In your gallery or any other app, tap that app's button for sharing.
2. Choose {app}. If you have more than one device on, pick the one that hands out the file. It has to stay on while people download.
3. Tap **QR code**.

   ![The window that opens over the other app, with the buttons QR code and Add to folder](phone-share)

4. Let the other person scan it. They need no app.

   ![The QR code with the time it works, and buttons for more time](phone-shareqr)

It says **Making the link…**, then **Sending 1 of 3…** while the files go to your device. When they're there, they're ready to download. You can close the window: sending goes on.

Such a link works for half an hour. Tap **+30 min**, **+1 day** or **+1 week** for more, a week at most. After that the copy on your device is deleted by itself.

If you share a web address, the QR code is that address, and nothing is uploaded.

## Put it in a folder

Tap **Add to folder** instead, choose a device and a folder, then **Save here**. If the device is off, the file waits on the phone and goes when it's back.

## A link to a file that's already on a device

1. In **Files**, open the file.
2. Tap **Share link**. For a folder, tap the three dots, then **Share link to this folder**.
3. Under **Works for**, choose how long. **Password (optional)** and **Download limit (optional)** are extra protection.
4. Tap **Create link**.

   ![Making a link on the phone: how long it works, a password, a download limit](phone-newlink)

5. It says **Link ready**. Tap **Copy** or **Share**.

   ![The finished link with its QR code](phone-linkready)

## A link to something on the phone

With [a server of your own](burrow-connect), **Share link** is also there for the files and folders on **This phone**. The link has the server's address. Your phone sends the files to the server, because a phone sleeps too often to hand them out itself. Until all of them are there, the link says **being sent**, and whoever opens it sees only what has arrived. What a backup has brought there already isn't sent again. When the link ends or you delete it, the files sent for it are deleted on the server. Your backup stays.

For something on a computer you can turn on **Keep a copy on** the server, so that the link works while the computer is off.

## Your links

**Links** has all of them, from every device that's on. Each has three buttons: copy, show the QR code, share. Behind the QR code you can give the link more time, turn it off with the switch **Link works**, or **Delete link**.

![One link with its QR code, more time, the switch Link works, and Delete link](phone-linkmore)

It asks **Delete this link?** The file itself isn't touched, except for files you sent only for the link: those are deleted with it. Links under **Not working** have ended or are off.

A computer shows more, such as [every visit](manage-links).

## What happens behind it

A quick link has to be served by a device that stays on, so the phone copies the files to one of your computers or your NAS first. They lie there in a place of their own, not in your folders.

## Limits

- You need a computer or NAS that's on and shares a folder.
- Quick links are for files, text and links. A whole folder needs a link from **Files**.

## If something goes wrong

| What you see | What to do |
|---|---|
| **None of your devices is on** | A link needs one of your computers or your NAS to be on and sharing a folder. Turn one on |
| **Sign in first** | Open {app} and sign in, then share again |
| **Pair Burrow first** | In the Burrow edition: open the Burrow app and scan the code from Burrow's Settings |
| There was nothing to share. | The other app handed over nothing. Try sharing the file itself |
| Attic NAS is asleep or off, so its links aren't listed. | Wake it. Its links don't open for others either |
| That device isn't on your account any more. | It was removed. Choose another |
