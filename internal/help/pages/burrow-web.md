---
title: Your files in the browser
about: The web UI of your own server. Folders of the NAS and of every device side by side, one search over all of them, and what each part of the page is for.
for: server
words: web ui, web interface, file manager, browser, all files, all devices, search nas, upload in browser, move files, drag and drop, download zip, favorites, star, activity, overview, storage chart, recently deleted, trash, theme, dark mode, sign out, version, device is off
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
- You can't make links or favorites for them, and you can't drag a file from one device to another. Download it and upload it on the other one, or use [the drive](drive) for that.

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

## If something goes wrong

| What you see | What to do |
|---|---|
| Your devices can't be shown right now. | The NAS works, this part doesn't answer. Choose **Try again**. If it stays, look under **Settings**, **Connect** |
| It says that a device is off | Wake it, or start {app} there |
| It says that a device is out of reach | It's on, but nothing gets through. Check its internet connection |
| No folders are shared on it. | Open {app} on that computer and [choose folders](share-folder) |
| No libraries are enabled. | An admin chooses them under **Settings**, **Libraries** |
| No folders are shared with you yet. | Ask an admin for [access](burrow-users#folder-access) |
| The page is empty after an update | Reload it with `Ctrl+Shift+R` |
| sign in required | You were signed out. Sign in again |
