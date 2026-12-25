---
title: Your files in the browser
about: The web UI of {server}. The folders of the NAS, one search over all of them, and what each part of the page is for.
for: server
words: web ui, web interface, file manager, browser, search nas, upload in browser, move files, drag and drop, download zip, favorites, star, activity, overview, storage chart, recently deleted, trash, theme, dark mode, sign out, version
related: server-app, burrow-links, burrow-users, burrow-settings
---

Open your server's address and sign in. This page is about {server} by itself. If yours is [the server for your devices too](burrow-connect), the browser shows [{app}](server-app) and not this.

![The first page with the folders of the NAS and the search field](web-home)

## Find your way

| Part | What it's for |
|---|---|
| **Library** | The folders of the NAS, your **Favorites** and **Recently deleted** |
| **Links** | [What you share with other people](burrow-links) |
| **Activity** | What changed in your folders, and who opened your links |
| **Overview** | How much there is: **Size by library**, **Size by type** and **Changes per day** |
| **Users** | [People and what they may open](burrow-users). Only admins see it |
| **Settings** | [Everything you can set](burrow-settings), and **Sign out** under **Account** |

## Open and change files

Choose a file to see it at the side. Pictures, films, music, PDF and text show there. Double-click a folder to open it, or choose its name.

![A file with the path at the top and Download at the side](web-file)

From the side you can **Download** a file, or a folder with **Download .zip**, **Copy path**, **Rename** and **Delete**. The star makes it a favorite. In a folder there are **Upload** and **New folder**.

- **Upload:** drag files or whole folders from your computer onto any folder.
- **Move:** drag a row onto another folder of the same device, or onto the path at the top.
- **Delete** asks once more: **Move to trash**.

## Search

Type in the field at the top, or press `/` first. Every word has to appear somewhere in the name or the folder's name.

![Results for the word norway](web-search)

You can choose a type, the order and one library. `-word` leaves something out, `ext:pdf` looks for one kind of file.

The arrow keys go through the results, and `Enter` opens one.

## Get something back

**Recently deleted** keeps what was deleted, and what an upload replaced, for 30 days. Choose **Restore**. Admins can also see **Everyone's**.

## Activity

**File changes** lists what was added, changed and deleted in the folders you can see, for up to 180 days. **Link activity** has every visit to your links, with the address the person came from.

## What happens behind it

The numbers at the bottom left say how many files there are and when they were last indexed. Changes show up within seconds, and a full scan makes up for anything missed.

## Limits

- You stay signed in for 30 days in a browser.
- Not every kind of file has a preview. HEIC and RAW pictures and Office files have to be downloaded.
- Search looks at names, not into files.

## If something goes wrong

| What you see | What to do |
|---|---|
| the connection to the other Burrow broke | The connected NAS went away. Try again when it's back |
| No libraries are enabled. | An admin chooses them under **Settings**, **Libraries** |
| No folders are shared with you yet. | Ask an admin for [access](burrow-users#folder-access) |
| The page is empty after an update | Reload it with `Ctrl+Shift+R` |
| sign in required | You were signed out. Sign in again |
| that file or folder isn't there any more, or you can't open it | Reload the folder. Someone moved or deleted it, or your access changed |
