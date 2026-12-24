---
title: Rename or remove a device
about: Give a device a name you recognize, or take one off your account when you sell it, lose it, or don't need it.
for: computer, android
words: rename, change device name, remove device, delete device, unlink, stolen laptop, sold computer, lost phone, kick out, revoke device, deauthorize
related: devices, lost-devices, sign-out
---

## Rename the device in front of you

1. Open **Settings** and find **Name of this device**.
2. Choose **Rename**. In the window **Rename this device**, type the new name and choose **Rename**.

Your other devices show the new name within seconds. A folder with that name appears on their drives too. To rename another device, do it on that one. On a phone, open **Devices**, tap the phone, then **Rename**.

A name has up to 60 characters and can't have any of these in it: `/ \ : * ? " < > |`

## Remove a device

If you have the device and don't want it on the account, you can also [sign out on it](sign-out).

1. Open **Devices** and choose the device.
2. Choose **Remove from account**.
3. Type its name, so the wrong one isn't removed by mistake.
4. Choose **Remove device**.

   ![The question before a device is removed, with a field for its name](remove-ask)

It says that the device **was removed**. If that ended your recovery code, a new one is offered right away. Save it.

On a phone, tap the device, then **Remove from the account**, then **Remove**. It says first: It can no longer reach your other devices, and they can't reach it. Its files stay on it. Join codes you handed out stop working.

## What removing does

- The device can't open your other devices any more, and they can't open it. This holds from the moment they hear of it, which takes seconds if they're on.
- Links to its files stop working. Links it made to files on your other devices **still work**. {app} says **Check your links.** on those devices, so you can turn them off.
- [Join codes](join-code) made on it stop working, and so does your [recovery code](recovery-code) if that device made it.
- **Its files stay on it.** So does everything it has already copied. {app} can't erase another device.

If it was stolen, also change the password of your Google or Apple account, or [the one for your server](password#change-your-password), and use the maker's own way to lock or erase it.

## What the removed device shows

It says **This device was removed from your account**. Nothing on it was deleted. It can sign in again and has to be approved like a new one.

If a device of yours says that and you didn't do it, look at **Devices** on another one. Somebody with access to one of your devices removed it.

## What happens behind it

Removing writes a signed line into your account's device list, and your devices agree on a new key for what the server keeps sealed. The removed device doesn't get the new key. If the server tried to hide the removal, your devices would still tell each other when they talk.

## If something goes wrong

| What you see | What to do |
|---|---|
| **That device isn't on your account any more** | It was removed already, perhaps from another device |
| **Something is wrong with your device list.** | Read the sentence next to it. It names what to check. If it's about a device you don't know, choose **Show devices** and remove it |
| Pick a name of up to 60 characters without / \ : * ? " < > \| | Choose another name |
| There is no **Remove from account** | The device you're on is a NAS, or it's the device itself. Use **Sign out** for that one |
