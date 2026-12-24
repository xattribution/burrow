---
title: Show the folders of another machine
about: Show a Windows share, a Synology, TrueNAS or Unraid folder, or another {server} as one more library in yours.
for: server
words: connected nas, smb, samba, cifs, windows share, network share, unraid, second machine, mount share, another burrow, api token, fingerprint, remote library, link to my nas
related: burrow-web, burrow-users, burrow-settings, add-nas
---

Your {server} can reach other machines at home and show their folders as libraries of its own. Only admins can add one. If you want a NAS to be a **device** on an account, with {app}'s container on it, [do this instead](add-nas).

## Connect a share

1. Choose **Settings** and go to **Connected NAS**.
2. Type a **Name**. It's the library's name for everyone, and can't be changed later. Leave **Kind** at **SMB share**.
3. Type the **Address**, and the **User name** and **Password** you use on that machine. Leave **Port** empty.
4. Type the name of the **Share**, or choose **Find shares** and pick one.
5. Choose **Connect**.

   ![Connected NAS with a name, an address, a user name, a password, the share Media, and Connect](web-remote)

It shows up under **Library**. Admins see it at once. Give others [access](burrow-users#folder-access) as with any folder.

**Start in folder** shows only a part of the share, such as `Projects/2026`.

## Connect another {server}

1. On the other one, choose **Settings**, **MCP and API tokens**, **New token**. Choose the folders, tick **Scripts can also use this token on the REST API**, and copy the token.
2. On yours, choose **Another Burrow** as the **Kind**. Type its **Address** and paste the **API token**.
3. If it uses its own certificate, also paste the **Certificate fingerprint**. It's in the other one's log at each start.
4. Choose **Connect**.

An admin who has another {server} on the phone can also hand it over from there with [Link to my NAS](phone-pair).

## Use it

Open, watch, upload, rename and delete as anywhere else. You can drag files between it and your own libraries: they're copied first, and the original goes to **Recently deleted** afterwards.

**Remove** under **Connected NAS** ends the connection. No files are touched.

## What happens behind it

{server} speaks to the share itself. Your browser and your phones only talk to {server}. Passwords and tokens are kept encrypted, with a key in the state folder, and are never shown again.

## Limits

- Search, links and downloads as .zip don't cover a connected NAS.
- Its folders aren't on your other devices as a drive with a fast index. They're read live, so they're as fast as the network in between.

## If something goes wrong

| Message | What to do |
|---|---|
| couldn't connect to …: … | Check the address, that the machine is on, and that SMB is turned on there |
| the NAS turned down that user name and password | Try them on a computer. Some need the **Domain** |
| couldn't open the share …: … | Check the name with **Find shares**, and that this user may open it |
| signed in, but couldn't list the shares: … | Type the name of the share yourself |
| enter the NAS's address, like 192.168.1.20 | Only the address, without `smb://` or slashes |
| enter the NAS's address | The same |
| enter the share's name, like Media | Only the name, without a folder |
| that port isn't valid | Leave the port empty for 445 |
| give it a name that works as a folder name | Leave out slashes and dots at the beginning |
| another connection already has that name | Choose another |
| a folder on this NAS already has that name | The same |
| a connection can't be renamed; remove it and add it again | As it says |
| connected, but couldn't list it: … | The user may not read that folder, or **Start in folder** has a typo |
| could not add it: … | The reason stands behind it |
| could not read the stored connection | The file `remotes.key` in the state folder is gone or another one. Remove the connection and add it again |
| paste an API token made on that Burrow | The field is empty |
| that Burrow didn't accept the token; make a new one there | It was deleted, or doesn't allow the REST API |
| that Burrow's certificate doesn't match the fingerprint | It has a new certificate, or something else answers there. Compare the fingerprint in its log |
| the certificate fingerprint should be 64 hex digits | Copy all of it |
| the other Burrow didn't answer a range request | It's a very old version. Update it |
| the connected NAS isn't answering | It's off or asleep |
| the connected NAS it was on is gone | The connection was removed, so this can't be restored here |
| no such connection | Someone removed it. Reload the page |
| folders on a connected NAS can't be downloaded as a zip yet | Download the files one by one, or copy the folder here first |
| those two folders are on different mounts; move it from the NAS instead | This is about two folders in your own library. Move it on the NAS itself |
