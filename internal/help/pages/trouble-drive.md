---
title: The drive
about: When the drive doesn't show up, can't be turned off, or a program can't save to it. With every message.
for: computer
words: drive missing, drive not showing, fuse error, mount failed, explorer hangs, finder can't connect, can't save to drive, ntfs, unmount, read only drive, cloud files
related: drive, drive-changes, trouble-reach
---

## The drive doesn't show up

1. In **Settings**, look at **{app} drive**. A sentence in red under it says what's wrong. Look for it below.
2. Turn it off and on again.
3. Quit {app} from its icon next to the clock and open it again.
4. Restart the computer. A program that still has a file open there can keep the old drive in place.

If the folder is there and empty: no other device shares a folder, or you're signed out.

## Turning it on

| What you see | What to do |
|---|---|
| **This device can't show the drive** | The sentence next to it says why. Your files are all in the app |
| the drive works on Windows, macOS and Linux | There's none for this system |
| this user isn't allowed to use FUSE, which the drive needs | On Linux, ask the admin for access to `/dev/fuse`. On some systems you have to be in the group `fuse` |
| the drive needs a disk formatted as NTFS, and C: is on FAT32 | Windows can only do this on NTFS. Your home folder has to be on such a disk |
| this Mac can't mount network folders, which the drive needs | A part of macOS is missing or switched off by a company's rules |
| Windows didn't take the drive: … | Restart Windows and try again. If OneDrive or a similar program has trouble too, repair that first |
| macOS didn't mount the drive: … | Turn it off and on again. If macOS asks whether {app} may use network volumes, allow it |
| the drive can't be set up: … | The reason follows. Often {app} may not write in your home folder |
| the drive can't be shown: … | The same. Restart the computer if it stays |
| the folder for the drive can't be made: … | {app} may not write in your home folder |
| the folder for the drive can't be used: … | The same, or there's a file with that name |
| the home folder can't be found: … | Sign out of the computer and in again |
| the drive needs a folder for its cache | {app} may not write where it keeps its data |
| the drive's cache folder can't be used: … | The same, or the disk is full |
| the drive's cache can't be opened: … | Restart the computer. If it stays, turn the drive off, quit {app}, and open it again |
| another copy of the app is already running this drive | {app} is open twice, perhaps for another user of this computer. Quit one |

## Turning it off

| What you see | What to do |
|---|---|
| the drive can't be turned off: … | A program has a file open on the drive. Close it, also windows of Explorer or Finder, then try again |
| something of the drive couldn't be removed: 2 files still in C:\Users\Mara\{app} | They're files that were never sent, or that a program holds. Look at them before you delete the folder |

## Saving and changing files

Programs often show their own words for these. In [Changes from the drive](drive-changes) you see the exact ones.

| What you see | What to do |
|---|---|
| this folder is read-only | You can open its files and not change them. Save somewhere else |
| this folder is mounted read-only | The same. On a NAS that's `:ro` in its setup file |
| the disk is full | Make room on the device the folder is on |
| the file changed on its device | Somebody saved it there too. Yours is saved next to it with this computer's name |
| the file is still being written | Close it in the program, then it goes |
| the file isn't here any more | It was deleted before it was sent. Nothing to do |
| the file in the outbox is damaged | Save it again in your program |
| that change is gone | It was sent, saved or discarded |
| there is already something with this name | Choose another name |
| there is no such file or folder | It was moved or deleted on its device. Go up a folder and look again |
| this name can't be used | Leave out signs such as `: * ? " < > \|`. Windows can't show them |
| this is a file, not a folder | The kind changed on its device. Look again |
| this is a folder, not a file | The same |
| Not a folder | You chose a file where a folder was needed |
| the folder isn't empty | Delete what's in it first |
| the folder isn't on this computer yet | Open it once, then move it |
| the folder has files that aren't on this computer yet | Copy it instead of moving it, and delete the old one when the copy is complete |
| this can only be copied, not moved | Between two devices, copy. Then delete the old one |
| devices and shared folders are added and removed in the app | The first two levels can't be changed on the drive. Use [Devices](devices) and [Settings](share-folder) |
| the drive is off | Turn it on in **Settings** |

## It's slow

- The first time you open a folder or a file, it comes from the other device. After that it's faster.
- Programs that look through everything, such as virus scanners, backup programs or photo libraries, fetch every file. Leave the drive out of them.
- See [it's slow](trouble-reach#its-slow) for the connection itself.

## On Windows

A cloud sign next to a file means that it's on its device only. A green check mark means that this computer keeps it for a while. {app} clears the space again by itself.
