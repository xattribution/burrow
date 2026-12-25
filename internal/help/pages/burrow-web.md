---
title: Your files in the browser
about: The web UI of your own server. Folders of the NAS and of every device side by side, one search over all of them, and what each part of the page is for.
for: server
words: copy between devices, copy to pc, copy to nas, web ui, web interface, file manager, browser, all files, all devices, search nas, upload in browser, move files, drag and drop, download zip, favorites, star, activity, overview, storage chart, recently deleted, trash, theme, dark mode, sign out, version, device is off
related: burrow-devices, burrow-links, burrow-users, burrow-settings
---

Open your server's address and sign in. If it's [the server for your devices too](burrow-connect), the name is {app} and you see what follows. Without that it's called {server}, and shows the NAS alone.

![The first page with the folders of the NAS and of two computers, the search field and Add device](web-home)

## Find your way

| Part | What it's for |
|---|---|
| **All files** | The folders of the NAS, then those of each computer |
| **Library** | The folders of the NAS, your **Favorites** and **Recently deleted** |
| **Devices** | [Your computers and phones](burrow-devices). A green dot means that one is on |
| **Links** | [What you share with other people](burrow-links) |
| **Activity** | What changed in your folders, and who opened your links |
| **Overview** | How much there is: **Size by library**, **Size by type** and **Changes per day** |
| **Users** | [People and what they may open](burrow-users). Only admins see it |
| **Settings** | [Everything you can set](burrow-settings), and **Sign out** |

On a phone, **All files**, **Devices** and **Links** are at the top and the rest is under **More**.

## Open and change files

Choose a file to see it at the side. Pictures, films, music, PDF and text show there. Double-click a folder to open it, or choose its name.

From the side you can **Download** a file, or a folder with **Download .zip**, **Copy path**, **Rename** and **Delete**. The star makes it a favorite. In a folder there are **Upload** and **New folder**.

- **Upload:** drag files or whole folders from your computer onto any folder.
- **Move:** drag a row onto another folder of the same device, or onto the path at the top.
- **Delete** asks once more: **Move to trash**.

## Files on your computers

They work the same way as those on the NAS. Choose a folder under the computer's name.

![A file on Studio PC, with the path at the top and Download at the side](web-file)

- The computer has to be on. If not, the page says so and opens the folder by itself once it's back.
- You can't make links or favorites for them.

## Copy from one device to another

This works between the NAS and a computer, and between two computers.

1. Choose the file or folder, then **Copy to…** at the side.
2. Open the folder it should go into, on any device. **New folder** makes one.
3. Choose **Copy here**.

Or drag the row onto a folder of the other device, also in the side bar. Between two devices that always copies, and the original stays.

**Transfers** shows how far it is. You can close the page: the NAS does the copying. If a device goes off or to sleep meanwhile, the copy waits up to a week and goes on where it stopped. To go on with a copy that ended early, copy the same folder to the same place again and choose **Copy what's missing**. **Cancel** ends it, and files that are already there stay.

Nothing is ever replaced. If the name is taken, you choose another. A file that can't be copied is left out and named, and the rest goes on.

## Search

Type in the field at the top, or press `/` first. Every word has to appear somewhere in the name or the folder's name.

![Results for the word norway, first from the NAS, then from the other devices](web-search)

The NAS answers first. Then comes one part for each computer that's on, and the page says which one **wasn't searched** because it's off. The buttons on top jump to each device.

You can choose a type, the order and one library. `-word` leaves something out, `ext:pdf` looks for one kind of file.

The arrow keys go through the results, and `Enter` opens one.

## Get something back

**Recently deleted** keeps what was deleted, and what an upload replaced, for 30 days. Choose **Restore**. For a file from a computer, choose the computer at the top first. Admins can also see **Everyone's**.

## Activity

**File changes** lists what was added, changed and deleted in the folders you can see, for up to 180 days. **Link activity** has every visit to your links, with the address the person came from.

## What happens behind it

The browser only talks to the NAS. For a file on a computer, the NAS asks that computer over an encrypted channel, as a device of your account, and passes the answer to you. So the NAS can read what you open this way.

The numbers at the bottom left say how many files there are and when they were last indexed. Changes show up within seconds, and a full scan makes up for anything missed.

## Limits

- You stay signed in for 30 days in a browser.
- Not every kind of file has a preview. HEIC and RAW pictures and Office files have to be downloaded.
- Search looks at names, not into files.
- Phones open files and share none, so their folders aren't here.
- Copies go on by themselves after a restart of the NAS.

## If something goes wrong

| What you see | What to do |
|---|---|
| the connection keeps breaking off | The device goes on and off all the time. Start the copy again when it stays on, with **Copy what's missing** |
| the device can't read that file to its end | The disk of that device can't read this one file, or something keeps it to itself. The others arrive. Open the file there, then copy again with **Copy what's missing** |
| the connection to the other Burrow broke | The connected NAS went away. Try again when it's back |
| the file arrived damaged; it is sent again | Nothing to do. If it keeps happening, check that device's disk and memory |
| the other device gave an answer that makes no sense | Update {app} on that device |
| Your devices can't be shown right now. | The NAS works, this part doesn't answer. Choose **Try again**. If it stays, look under **Settings**, **Connect** |
| It says that a device is off | Wake it, or start {app} there |
| It says that a device is out of reach | It's on, but nothing gets through. Check its internet connection |
| No folders are shared on it. | Open {app} on that computer and [choose folders](share-folder) |
| No libraries are enabled. | An admin chooses them under **Settings**, **Libraries** |
| No folders are shared with you yet. | Ask an admin for [access](burrow-users#folder-access) |
| The page is empty after an update | Reload it with `Ctrl+Shift+R` |
| sign in required | You were signed out. Sign in again |
| choose a folder to copy into | Open a folder first. A whole device can't be the target |
| a folder can't be copied into itself | Choose a folder outside of it |
| that file or folder isn't there any more, or you can't open it | Reload the folder. Someone moved or deleted it, or your access changed |
| too many copies are under way; let some finish first | Wait for one of them, or **Cancel** it |
| it was changed while it was being copied | Someone keeps writing to that file. Close it there, then copy it again |
| one file after another couldn't be copied: … | The reason follows. Often the disk is full or the folder is read-only |
| the connection to … keeps breaking off | Check that device's network, then start again |
| … was away for too long | The device was off for more than a day. Turn it on and start again |
| … isn't on your account any more | It was removed. [Add it again](burrow-devices) |
| the other device no longer has the part that was sent | Start the copy again |
| That copy isn't there any more. | It ended, or the NAS was restarted. Look in the target folder |
