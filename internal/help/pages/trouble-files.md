---
title: Files, folders and uploads
about: Every message about opening, changing, copying and uploading files, with what it means and what to do.
for: computer, android, server
words: file error, permission denied, can't open file, disk full, no space, already exists, upload failed, can't delete, can't move, read only, damaged file, file won't open, can't open, free up space
related: open-files, change-files, upload, recently-deleted, trouble-reach
---

Most messages name the reason in one sentence. Look for a few of its words here, or type them into the search.

## Not found, or not allowed

| What you see | What to do |
|---|---|
| not found | It was moved, renamed or deleted, or it isn't in a shared folder. [Search](search) for it |
| that folder isn't there any more | The same |
| can't open this folder | The same, or {app} may not read it on that device |
| path not available | The folder isn't shared any more, or its disk is gone |
| that file can't be opened | {app} may not read it, or another program has locked it. Close that program |
| that file can't be opened any more | It went away while it was being read |
| could not read the file | The disk has a problem, or the file is locked |
| The folder couldn't be opened | Your system couldn't show it. Open it yourself in Explorer or Finder |
| you can't change this folder | It's read-only on that device. On a NAS that's `:ro` in its setup file |
| {app} isn't allowed to open that folder | The system keeps it from other programs. Change who may open it, or choose another |
| That folder isn't shared | You stopped sharing it already |
| that is a folder | A file was expected. Open it as a folder |
| that isn't a folder | A folder was expected |
| not a folder | The same |
| use zip for folders | A folder can only be downloaded as a zip |

## Names

| What you see | What to do |
|---|---|
| something with that name is already there | Choose another name. Nothing is replaced |
| that isn't a valid name | Leave out `/` and `\`, and don't use `.` or `..` |
| names starting with .burrow- are reserved | Choose another name |
| names like that are hidden (Settings > Hidden names), so it can't be created here | Names such as `.DS_Store` or `Thumbs.db` aren't shown. On a self-hosted server an admin can change the list |
| too many files with that name | There are hundreds of numbered copies. Clean up, or use another name |

## Moving, copying and deleting

| What you see | What to do |
|---|---|
| a folder can't be moved into itself | Choose a folder outside it |
| library folders can't be moved or deleted from here | That's a shared folder itself. [Stop sharing it](share-folder#stop-sharing-a-folder) instead |
| this folder holds something you can't change, so it can't be moved or deleted | A part of it is read-only |
| this folder is a separate mount; it can't be moved or deleted from here | Another disk is mounted there. Do it on the device itself |
| it was changed in the meantime | Somebody saved it while you did something else. Look at it again, then decide |
| copied, but the original couldn't be deleted: … | Both are there now. Delete the old one yourself |
| copied, but 3 file(s) you can't read were left where they were | {app} may not read those. Copy them on the device itself |
| couldn't copy report.docx: … | The reason follows. Often the disk is full |
| couldn't make the folder Photos: … | The same |
| couldn't read Photos: … | {app} may not read it, or the device went away |
| couldn't open report.docx: … | The same |
| couldn't read report.docx from the middle | The other device can't go on in the middle of a file. The copy starts it again |
| could not write into Photos | It's read-only, or the disk is full |
| could not create the folder | The same |
| could not delete it | It's locked by a program, or read-only |
| could not delete | The same |
| could not move it to the trash | The same. Nothing was deleted |
| could not make room in the trash | The disk is full or read-only. Nothing was deleted |
| could not record the deletion | The disk with {app}'s own data is full. Make room, then look in [Recently deleted](recently-deleted) |
| could not keep the old version in the trash | The file wasn't replaced. Make room on the disk |
| could not record the old version | The same |
| too many at once (1000 at most) | Select fewer |
| no such job | {app} was restarted while it copied. Look at how far it got, then start again |

## Disk space

| What you see | What to do |
|---|---|
| there isn't enough free space on this computer | Make room on this computer |
| the file couldn't be written; the disk may be full | The same |
| the server is almost out of space; try again later | Make room on the device that gets the files. {app} always leaves a little free |
| could not write | The disk of that device is full or has a problem |
| could not write the file | The same |
| could not store it | The same |
| could not save this device's settings | The same |

## Uploads

| What you see | What to do |
|---|---|
| upload interrupted | The connection broke. Choose **Try again** |
| could not start the upload here | {app} may not write there, or the disk is full |
| no such upload | It was canceled, or is older than a week. Start again |
| the upload's partial file is gone; start again | Start again |
| upload state is damaged; start again | Start again |
| the file arrived damaged (checksum mismatch); send it again | Send it again. If it happens often, check the disk and the memory of both devices |
| too many unfinished uploads; finish or cancel some first | Finish or cancel some. They also end by themselves after a week |
| could not make the folder … | The disk or the folder takes no more folders there. Look at the rights and the free space on the device |
| that is more files than Burrow keeps track of; send them as a .zip | One folder or link takes about a million files. Pack very large trees first |
| could not make room for the file | The link the files belong to has ended, or the disk is full |

## Pictures and search

| What you see | What to do |
|---|---|
| image too large | There's no preview for very large pictures. Open or download it |
| search has too many words (12 at most) | Use fewer |
| search is too long (256 characters at most) | Use fewer letters |
| this folder has too many files to sync (300,000 at most) | Sync a folder inside it |

## Rare ones

These point to a problem on the device itself. Restart {app} there. If it stays, look whether the disk is full or damaged.

- could not save that change
- could not save the device
- device not found
- couldn't decrypt: wrong key or damaged data
- sentences that end with words from the system, such as "input/output error"
