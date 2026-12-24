---
title: Back up and sync folders
about: Copy new photos to a computer or NAS by themselves, or keep a folder on the phone and one on another device the same.
for: android
words: photo backup, camera upload, automatic upload, sync folder, two way sync, offline folder, google photos alternative, backup phone, wifi only, photos off my phone, transfer photos, mobile data, cellular data
related: phone-files, phone-settings, add-nas
---

## Back up your photos

1. Open **Sync**, the screen called **Sync and backup**, and tap **Add a folder**.
2. Under **What on this phone?**, tap **Photos and videos** and allow access to all of them.

   ![The choice between all photos and videos, and a folder](phone-syncwhat)

3. Choose the device, then the folder on it.
4. Tap **Use this folder**. The button at the top right makes a new folder.

   ![Choosing the folder on the other device](phone-syncwhere)

5. Under **Almost done** you see what goes where, such as "Back up to Attic NAS: Photos and videos ↔ Photos". Keep **Only on Wi-Fi** on unless you have plenty of mobile data. Then tap **Start syncing**.

   ![The last step with Only on Wi-Fi, Only while charging and Start syncing](phone-syncdone)

New pictures are copied within a few minutes after you take them.

## Sync a folder

Tap **A folder** in step 2 instead. {app} asks **Which folder on the phone?** Then it asks **How should Camera sync?**, with the folder's name:

| Choose | What it does |
|---|---|
| **Back up to a device** | New and changed files go there. Deleting on the phone deletes nothing there |
| **Keep in sync both ways** | Additions, changes and deletes go both ways |
| **Keep a copy on this phone** | The folder there is copied to the phone and kept up to date. What you edit on the phone is kept as a copy |

Files that sync deletes on a computer or NAS wait 30 days in [Recently deleted](recently-deleted).

## Look after it

Tap a folder in **Sync** to see when it last ran, how many **files in sync** there are, and **Recent activity**. There you can also:

- **Sync now**
- **Pause** and **Resume**
- change **Only on Wi-Fi** and **Only while charging**
- **Stop syncing this folder**. It asks **Stop syncing Photos?** Nothing is deleted on the phone or on the other device; the two just stop being kept in step

Every folder is checked once an hour. If its device is off then, it's tried again later, and the others go on.

## When both sides were changed

With **Keep in sync both ways**, nothing is overwritten that you haven't seen. The two versions are both kept, and one of them gets "conflict", the name of the phone and the time in its name.

## What happens behind it

The phone remembers what both sides looked like the last time they agreed. So it can tell a file you added on one side from one you deleted on the other, and an interrupted sync goes on where it stopped.

## Limits

- To make room on the phone, first check that a photo has arrived on the other device. Then you can delete it on the phone: with a backup it stays on the other device.
- Android decides when apps may work in the background. If it saves battery hard, syncing can be late. Allow {app} to run in the background in Android's settings.
- **Photos and videos** is always a backup, never both ways.
- Files whose names Android can't use, and very big folders with more than 300,000 files, are left out or refused, and {app} says so.
- Signing out stops syncing with your devices. Nothing is deleted. You set the folders up again after you sign in.

## If something goes wrong

| What you see | What to do |
|---|---|
| To back up every photo, allow {app} access to all photos and videos (not just selected ones). | Allow all in the window Android shows, or in Android's settings |
| {app} lost access to this folder on the phone. Pick it again. | Stop syncing it, then add it again |
| That device isn't sharing with this phone any more. | The device or the folder is gone. Check it under **Devices** |
| This folder was set up with another Burrow. To keep it on this one, remove it here and add it again. | You paired the phone with a different server. Do as it says |
| Some files in Photos didn't sync | The notification names the first ones and why. Often the other disk is full |
| this folder has too many files to sync (300,000 at most) | Sync a smaller folder in it |
