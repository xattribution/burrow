---
title: Upload files
about: Put files from this computer into a folder on any of your devices, by choosing them or dropping them in.
for: computer
words: send files, copy files to nas, drag and drop, add files, transfer, move to another device, resume upload, pause upload, upload folder, copy file to another computer, send large file, big file, transfer files
related: open-files, change-files, drive, phone-share
---

If the files are on the computer you're using and the folder is on another device, this is the quickest way. With [the drive](drive) you can also copy them in Explorer or Finder. From a phone, see [send files from other apps](phone-share) and [the phone's files](phone-files).

## Upload

1. Open **Files** and go to the folder the files should be in.
2. Choose **Upload** and pick the files, or **Upload folder** for a whole folder with everything in it.

   ![A folder with the buttons New folder and Upload](upload-start)

You can also drag files or whole folders from your desktop into the window. Drop them on a folder in the list to put them in there. {app} says where they will go.

At the foot of the navigation you see how far they are, on a small screen at the bottom. Open it with the arrow. There, choose **Pause** to stop one for now and **Resume** to go on, or the cross to cancel it.

![A folder while three files are uploaded: the line at the foot of the navigation says so](upload-tray)

## If the connection breaks

{app} waits and goes on from where it stopped, for as long as it's open.

After you closed it, go to the same folder and drop or choose the same files or folder again within six days. Only what is missing is sent, and what is there already isn't sent twice.

## If a file can't be sent

The others go on. The panel names each file that wasn't sent and says why. **Try again** sends only those.

## If the name is taken

Nothing is replaced. The new file gets a number, such as "Budget (2).xlsx", and the panel says **Saved as** with the new name.

## What happens behind it

Large files go in pieces, several at a time, and small ones go many at once. The other device checks every piece against a checksum, puts them together out of sight, and the file appears in the folder when it's complete. So nobody ever opens half a file.

## Limits

- Keep {app} open until the panel says that the files are uploaded.
- You can't upload into a read-only folder. The button isn't there then.

## If something goes wrong

| What you see | What to do |
|---|---|
| The connection to Attic NAS was lost. | Check that the device is on, then choose **Try again** |
| The device dropped this upload. Try again to start over. | It was unfinished for more than a week. Choose **Try again** |
| It was refused (error 500). | The device didn't say why. Choose **Try again**, and look whether its disk is full |
| The dropped files couldn't be read. | Drop them again. Files inside another program, such as a mail, have to be saved first |
| the server is almost out of space; try again later | Make room on the device that gets the files |
| too many unfinished uploads; finish or cancel some first | Finish or cancel some in the panel |
| the file arrived damaged (checksum mismatch); send it again | Choose **Try again** |
