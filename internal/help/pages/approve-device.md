---
title: Approve a new device
about: Let another computer or phone into your account by typing six digits. Without that, signing in isn't enough.
for: computer, android
words: add a device, new phone, new computer, second device, six digits, verification code, confirm, pair, waiting for your other device, let in, switch to new phone, move to new computer, replace computer, new laptop
related: start-computer, share-folder
---

You need both devices in front of you: the new one, and one you already use. A computer or phone can approve. A NAS can't, unless it's also [your server](burrow-devices): then signing in and choosing **Add this device** is enough, and you don't need this page.

## Approve it

1. Install {app} on the new device and sign in with the same account. It says **Approve this device on one you already use** and waits. If it only says **Approve this device**, your server is a NAS and you can also [do it in a browser](burrow-devices#let-an-earlier-version-in-from-the-browser).

   ![The new device, waiting to be approved on one you already use](approve-wait)

2. Open {app} on the device you already use. It says that a new device wants to join. Choose **Review**.

   ![The message that a new device wants to join, with the button Review](approve-notice)

   Six digits appear on the new device now, under **Type these digits on your other device**.

   ![Six large digits on the new device](approve-digits)

3. The device you already use asks **Let this Mac join?**, or whatever the new device is. Type the digits there.
4. Choose **Approve**.

   ![The question on the device you already use, with a field for the six digits](approve-type)

   It says **Approved**, with the same digits.

   ![The device you already use, after approving: the word Approved and the six digits](approve-done)

5. Look back at the new device. If the other one says **Approved** with the same digits, choose **Yes, the same**.

   ![The new device asks whether the other one says Approved with these digits](approve-same)

The new device says **Joining your account** for a moment, then shows the folders of your other devices.

### If the device you already use is a phone

1. Open {app} on the phone. It asks whether to let the new device in. If it's the one in front of you, tap **It's mine**.
2. Type the six digits that the new device shows.
3. Tap **Let it in**. If it isn't your device, tap **Not mine** in the first step.

   ![The phone, with a field for the six digits and the button Let it in](approve-phone)

The phone says **Approved** with the digits. Then go on with step 5 above.

> **Only approve a device that is yours and in front of you.** It can open, change and delete files in every shared folder on all your devices, and add or remove devices.

## If you didn't ask for it

If your device says that a new one wants to join and it isn't yours, choose **Review**, then **Don't allow**. It says **The device wasn't added**. Someone has signed in as you, so change your password too: at Google or Apple, or [on your server](password#change-your-password). They couldn't see your files.

## Why there are digits, and why you're asked twice

Anyone who gets into your Google or Apple account, or has your username and password, could sign in. The digits make sure that the device asking is the one you're holding.

They also protect you from the server. Both devices work out the digits by themselves from their keys. If something in between had swapped the keys, the digits would be different. That's why the new device asks what the other one says: only you can see both screens. A swapped device would get past this by luck once in a million attempts.

## Limits

- The new device waits ten minutes. After that, sign in on it again.
- After three wrong tries the request is turned down.
- If you can't have both devices with you, use a join code: **Devices**, then **Add device**. It lets one device in without digits, so treat it like a password.

## If something goes wrong

| What you see | What to do |
|---|---|
| Those digits don't match the ones on the new device | Type them again, as the new device shows them now |
| Those digits don't match either, so the request was turned down; start again on the new device | Sign in on the new device again and type the new digits. After three wrong tries the old ones are no use |
| The new device didn't answer; check that {app} is open there | Open {app} on the new device and keep it on the screen, then choose **Review** again |
| That request is gone; start again on the new device | It took too long. Sign in on the new device again |
| **This device wasn't added** | The new device says why under it. If it says so, first look at **Devices** on your other device and remove this one if it's listed there. Then choose **Try again** on the new one, or sign in again if there's no such button |
| **That device stopped asking** | Somebody canceled on the new device, or its ten minutes were over. Sign in on it again |
| **None of your devices can approve this one** | Only devices such as a NAS are left. Choose **Use recovery code** |
| The new device shows other digits than the approving one | Choose **No**. Then try again. If it happens twice, don't go on: something between your devices isn't right |
