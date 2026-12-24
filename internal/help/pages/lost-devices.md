---
title: When you've lost a device, or all of them
about: What to do about one lost or stolen device, how to get back in with your recovery code, and what's left without it.
for: computer, android
words: stolen, lost phone, lost laptop, broken computer, locked out, start over, new computer, can't approve, no other device, reset account, lost everything
related: recovery-code, remove-device, sign-out
---

## You lost one, and have another

1. On a device you have, open **Devices** and [remove the lost one](remove-device).
2. If it's stolen, change the password of your Google or Apple account, or [the one for your server](password#change-your-password).
3. If {app} offers a new recovery code, save it.

The lost device can't open anything from then on. Files that were on it stay on it.

## You lost all of them, and have your recovery code

1. Install {app} on a new device and sign in with the same account.
2. Choose **Use a recovery code** and type it.

   ![The new device, waiting for approval, with Use a recovery code below](lost-waiting)

3. {app} shows the devices on your account and asks **Are these devices all still yours?** If there's one, it asks **Is this device still yours?**
4. Choose **Remove** next to each one that is lost, stolen, sold, or unknown to you.
5. Choose **All of these are mine**, or **It's mine**. On a phone the buttons are **Yes, all are mine** and **Yes, it's mine**.

   ![The list of devices to check, with a button to remove each](lost-check)

6. Make a [new recovery code](recovery-code) when {app} asks for it.

Until step 5 nothing is shared with the devices on the list. The server could show an old list, with a device you removed long ago, and only you can tell.

## You lost all of them, and have no code

You can start over with a new device list.

1. Sign in on the new device with the same account.
2. Choose **I have no other device**, or **I have no code** if only a NAS is left. A window asks **No other device?**
3. Choose **Start over**.

   ![The window that explains starting over](lost-over)

**No file is deleted by this**, because {app} never had your files. They're on the devices they were on. But:

- All your other devices are taken off the account, a NAS too, and have to be added again.
- Their links stop working.
- You choose the folders to share again.

Starting over is refused while a computer or phone on the account was on during the last day. If you can get to that device, approve the new one there. If you can't, wait a day, or delete the account on [the account page](account-page) and sign up again. On a server with usernames and passwords, signing up again takes [a new invitation](own-logins#invite-someone).

## What happens behind it

A server that could let you in without your devices or the code could let in anyone. So it can't. It keeps your device list, but only your devices and your code can sign a change to it.

## If something goes wrong

| What you see | What to do |
|---|---|
| Another computer or phone on this account was on in the last day. Approve this device there. If you no longer have it, delete the account on the website and sign up again; no files are lost. | As it says. If you find the device, it's the quicker way |
| **None of your devices can approve this one** | Only devices such as a NAS are left. Choose **Use recovery code** |
| the list of devices just changed; look at it again | Another device joined or left a moment ago. Read the list once more |
| Sign in again to do this. | Starting over needs a fresh sign-in. Cancel, sign in, and try again |
