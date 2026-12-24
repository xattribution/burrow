---
title: Links, shared folders and file drops
about: On your own server you can give anyone a file, collect files behind one link that stays the same, and let people send you files without an account.
for: server
words: share link on nas, qr code, password, expiry, download limit, custom link name, note, collection, shared folder, file drop, upload link, let people upload, turn off link, delete link, who opened my link, download count, extend link
related: burrow-web, burrow-users, burrow-settings, make-link
---

These links lead to files on the NAS. They work as long as it's on, for everyone who has the address. The page people see is the same as for [other links](open-link).

## Share a file or folder

1. Open the folder and choose the file. For the folder you're in, choose **Share this folder**.
2. Choose **New link** at the side.
3. Set when it **Expires**, and what else you want: a **Password**, a **Download limit**, a **Note to recipient**, or a **Custom link name** in place of the random one.
4. Choose **Create link**. The address is copied.

   ![The options of a new link: Expires, Password, Download limit, a note, a name, and Create link](web-newlink)

A random name is much harder to guess than one you made up. Use a password with your own names.

## One link, many files

A **shared folder** is a link whose contents you keep changing. The address stays the same.

1. Under **Links**, choose **New shared folder** and give it a name.
2. Choose **Create shared folder**.
3. Add to it from anywhere: choose a file or folder, then **Add to shared folder**. Admins can also **Upload files** into it.

What you add from the library is linked, not copied, so people always see the newest version. Admins can tick **Recipients can add files**.

## Let someone send you files

A **file drop** only takes files. People see nothing of yours, not even what others sent. Only admins can make one.

1. Under **Links**, choose **New file drop**.
2. Type a **Name**. It's also the name of the folder the files end up in, inside the drop folder.
3. Set when it **Expires**, and a password if you like.
4. Choose **Create file drop**, and send the address.

   ![A new file drop with a name, when it expires, and Create file drop](web-drop)

If a file with that name is there already, the new one gets a number.

## Look after your links

**Links** shows each one with its state, when it ends and how often it was downloaded. Admins see everyone's.

![The list of links with their state, owner, end and downloads](web-links)

Choose one to see who opened it, to **Save changes** to its password or its end, to show the QR code, or to:

- **Turn off** and **Turn back on**. The address stays the same
- **Reset download count** when the limit was reached
- **Delete link**, which can't be undone. For a shared folder or a drop you can **Also delete the files uploaded to it**

## What happens behind it

A link is a line in the database that points to the file. Nothing is copied. It works with the rights of the person who made it: if they lose the right to share that folder, or are turned off, the link stops.

A visitor who tries many wrong addresses or passwords is blocked for 15 minutes.

New links are built from the **Public address** in Settings. Without one they have the address of [the server for your devices](burrow-connect), or the one you opened the page with.

## Limits

- Links to files on a [connected NAS](burrow-nas) or on one of your computers aren't possible here.
- **Download limit** counts each browser once per file.
- A file sent to a drop can have any size, unless an admin sets [a limit](burrow-settings#links). An upload that breaks off goes on where it stopped, for up to a week.

## If something goes wrong

| Message | What to do |
|---|---|
| custom link name: 6-64 letters, digits, - or _ | Choose a name like that |
| that link name is taken | Choose another one |
| give the shared folder a name | Type one |
| links to a connected NAS aren't available yet; move or copy the files here first | As it says |
| only admins can let recipients upload | Ask an admin to turn it on |
| this link has expired or was turned off | Turn it on again, or give it a later end |
| this link's owner is no longer active | The person who made it was turned off. Make the link yourself |
| share not found | Someone deleted it. Reload the page |
| shared folder not found | The same |
| no share with that id | The same, said to an AI |
| no shared folder with that id | The same |
| upload folder unavailable | The drop folder is missing, or {server} may not write there. Check `/drop` in the container's settings |
| could not pick a drop folder name | The same |
| could not pick an upload folder name | The same |
| could not delete the uploaded files | They may belong to another user. Delete them on the NAS |
| that file is over the … limit | An admin can raise [the limit](burrow-settings#links) |
| too many unfinished uploads on this link; try again later | 200 at once is the most. They go away a week after they stopped |
| could not start the upload | The disk is full, or {server} may not write to the drop folder |
| the unfinished file is gone; start again | Choose the file again |
