---
title: The {app} drive
about: See the folders of all your devices in Explorer, Finder or your file manager, and open and save files as usual.
for: computer
words: network drive, mapped drive, explorer, finder, file manager, mount, virtual drive, open in word, save to another computer, drive letter, fuse, open excel, edit a document, where is the drive, onedrive
related: share-folder, approve-device
---

The drive is a folder called {app} in your home folder. It has a folder for each device, and in it the folders shared there.

```
{app}
  Attic NAS
    Films
    Music
  Mara's MacBook
    Work
  Studio PC
    Documents
    Photos
```

## Turn it on

1. Open **Settings**.
2. Turn on **{app} drive**. It's off until you do.
3. Choose **Open** to see it in Explorer, Finder or your file manager.

   ![Settings, with the switch for the drive and the button Open next to it](drive-on)

From then on it's there each time {app} runs. Any program can open files on it and save to it.

## They're the real files

A file on the drive is the file on its device, not a copy.

- When you save a change, it goes to the device the file is on.
- **When you delete a file, it's deleted on that device.** It waits in **Recently deleted** there for 30 days.
- You can copy a file from one device's folder to another's. To move it, copy it first, and delete the old one when the new one has arrived.
- The folders of the devices themselves can't be renamed or deleted here. That's done in {app}.

## When a device is off

Its folder stays on the drive. You see the names you looked at before, but files don't open until it's back.

If you saved something for a device that went off, the change is kept on this computer and sent when the device is back, also after a restart. **Settings** says how many changes are still to send. Choose **Show** to see them.

![A change that waits for the laptop it belongs to, with buttons to save a copy or discard it](drive-outbox)

If the file was changed on its device in the meantime, yours doesn't replace it. It's saved next to it with this computer's name in it, such as "report (from Studio PC).docx".

## What happens behind it

Opening a folder asks its device for the names. Opening a file fetches the parts a program reads, encrypted all the way, and keeps them for a while so the next time is faster. On Windows the drive works the way OneDrive does, on a Mac it's a network volume, and on Linux it's a FUSE file system. It never needs an administrator.

## Limits

- Speed depends on the connection between the two devices. Away from home, the upload speed where the file is usually sets the pace.
- Windows needs version 1709 of Windows 10 or later, and a disk formatted as NTFS.
- Linux needs the `fuse3` package.
- A NAS or a server without a screen has no drive. Its files are on the drive of your computers.

## If something goes wrong

| What you see | What to do |
|---|---|
| The drive needs the fuse3 package. Install it with your package manager, for example: sudo apt install fuse3 | Do that in a terminal, then turn the drive on again |
| This system has no FUSE, which the drive needs | This Linux system can't show a drive. Use the files in {app} instead |
| There are already files in C:\Users\Mara\{app}. Move or rename that folder, then turn the drive on again | Something else made a folder with that name. Move it, then try again |
| The drive needs Windows 10 version 1709 or later | Update Windows |
| **1 change couldn't be saved on the other device** | Choose **Show**. You can choose **Try again**, **Save to Downloads** or **Discard** |
