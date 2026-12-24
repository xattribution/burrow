---
title: Add a device with a QR code or join code
about: Bring in another computer or phone with one code. It works once, for an hour, and needs no six digits.
for: computer, android
words: add phone, add computer, pair, qr code for a device, invite a device, BJ code, connect another device, second computer, join link, connect two computers, connect two pcs
related: approve-device, add-nas, remove-device
---

There are two ways to add a device. If you have both in front of you, sign in on the new one and [approve it with six digits](approve-device). A join code is quicker, and it works when the new device can't open a browser.

## On the device you already use

1. Open **Devices** and choose **Add device**.
2. Choose **Show QR code**.

   ![The window Add a device, with the button Show QR code](join-ask)

3. If the new device is a phone, scan the code with it.
4. If it's a computer, choose **Copy join code** and get the code there, for example with a password manager. Don't send it through a chat other people can read.

   ![The QR code, the join code as text, and the button Copy join code](join-code)

## On the new device

1. Install {app} and open it. On the first screen, choose **Use a join code** and paste all of it, including the part after the @.
2. Choose **Join**.

   ![The field for the join code and the button Join](join-use)

On a phone, choose **Scan a code** on the first screen instead. If you open a join link on a phone that's in use already, it asks **Join with this code?** first. The first device then says that the new one **was added**, and you can choose **Show** to see it.

### If the device you already use is a phone

1. Open **Devices** and tap **Add a device**.
2. Let the new device scan the QR code, or tap **Copy** or **Send** to get the text to it.

   ![The phone with the QR code that adds a device](phone-add)

## During the first setup

{app} offers this at once, as **Add your other devices**. You can choose **Later** and do it any time.

> **Treat the code like a password.** Whoever uses it gets a device on your account that can open, change and delete files in all your shared folders.

## What happens behind it

The code holds a key that your device has written into your account's signed device list, good for one new device. The new device proves that it has the key. That's why nobody has to compare digits, and why the server can't slip in a device of its own: it never sees the code.

If you use your own server, the code names it, so there's nothing else to type on the new device.

## Limits

- The code works once and for one hour. If you need another, make another.
- Removing the device that made the code, or signing out on it, ends the code.
- A NAS can't make codes. A computer or phone can.
- You can't use a code on a device that's on an account. Sign out there first.

## If something goes wrong

| What you see | What to do |
|---|---|
| A join code starts with BJ-. Copy all of it, including the part after @. | A part of the code is missing. Copy it with the button |
| that code isn't complete or has a typo | The same: copy it again |
| that code was already used, has expired, or belongs to another account | Make a new code |
| **This device is already on an account. The code is for another device.** | You opened the code on a device that doesn't need it. Open it on the new one |
| The device joined, but you don't know it | [Remove it](remove-device), then make a new code |
