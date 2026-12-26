---
title: {app} on your own server, in the browser
about: Your NAS shows the same app as your computers. Find the files of every device, let people in, take files from others, and set what only an owner sets.
for: server
words: web app, browser, nas in the browser, server settings, people, add user, invitation, second step, two-factor, authenticator, connected nas, smb, index, scan, direct connection, stun, notifications, favorites, shared folder, receive files, upload link, paired phone, burrow phone app, settings search
related: burrow-connect, server-signin, burrow-devices, make-link, transfers, ai-share
---

This is for a {server} that is [the server for your devices](burrow-connect). Open its address and sign in: you see {app}, with the folders of the NAS and of every computer that's on. A {server} without that line shows [its own page](burrow-web).

![The first page with the folders of the NAS and of two computers, the search on top and the button New](app-home)

Most of it works as on a computer, and has its own pages: [open files](open-files), [search](search), [change files](change-files), [upload](upload), [links](make-link), [transfers](transfers) and [recently deleted](recently-deleted). This page is about what a server adds.

## Find your way

| Part | What it's for |
|---|---|
| **New** | **New folder**, **Upload files**, **Upload folder**, **Receive files**, **Shared folder** and **Add device** |
| **Files** | What was added last, your favorites, and the folders of each device |
| **Links** | Everything you share, and every link that takes files |
| **Transfers** | What is on its way, and what has arrived |
| **Devices** | [Your computers and phones](burrow-devices) |
| **Activity** | What was added, changed and deleted, and who opened a link |
| **Settings** | Everything below. The search on top looks through the settings while you're there. **Help** is at the end |

On a phone the first four are at the bottom and the rest is under **More**.

**Add to favorites** is in the menu of a folder or file, and so is **Take off favorites**. **Copy path** is there as well, and answers **Path copied**. **Copy to** brings something to another device, and keeps the original.

## Take files from someone

1. Choose **New**, then **Receive files**. In a folder, choose **Receive files** there.
2. Give it a name such as "Photos from Mom", and choose the folder. If you haven't, it says **Choose the folder first.**

   ![Receive files: the name, the folder, and the button Make link](app-receive)

3. Choose whether files are sorted into folders, by sender or by day. With a password they can be sorted by day only: **a link with a password doesn't ask who is sending; sort by day instead**.
4. Choose **Make link** and send the link or the QR code.

The people you send it to need no account. They drop files or whole folders on the page, or use [the sending program](transfers) for very large ones.

**You can change the folder later** and the link stays the same: open the link and choose another folder. The page says **New files go to …**. What is halfway goes on there. You can bring along what has arrived, too. A link stays on the device it was made on. For another device, choose **Make another like this**. If that device says **… has an older version that can't change the folder. Update it first.**, bring it up to date.

## A shared folder for several things

A shared folder is one link to files from different places, and you can change what's in it.

1. Choose **New**, then **Shared folder**, and give it a name.
2. In the menu of any file or folder on the server, choose **Add to shared folder**. It then says **… is in …**.

If you allow it, people can add files of their own. Open the link in **Links** to see what's in it, take something out, or use **Upload files** and **Upload folder** there. If others have sent files into it, deleting the link asks what to do with them: **Delete link, keep uploads** or **Delete link and uploads**.

## Send a link

Choose **Share link** in the menu of a file or folder on any device. [Make a link](make-link) has the steps. In **Links**, **Not working** says why nobody can open one, and **Turned off** answers when you stop one. A link that stopped has **New link** beside it when there's a way to begin again.

## See what is on its way

**Transfers** shows copies between your devices and what others send. **Copying … to …** names both ends. **Pause** and **Go on** work for copies, also after the server was started again. **Stopped …** stands there once you end one. When nothing runs, it says **Nothing is on its way**. What has arrived has a menu: move it, **Make a link to** it, or **Take off the list**. The files stay when you take it off.

To hear about it, turn on **Transfers that end or stand still, and questions from AIs** under **Settings**, **Notifications**. Your browser asks once. If you said no then, the page says **Notifications are blocked for this page in the browser's own settings.** Allow them there, beside the address.

In **Activity** you can choose the time and the kind of change. **Nothing happened in this time** means that no file changed and nobody opened a link.

## Your sign-in

**Settings**, **Signing in** has your **Username** and the ways to get in:

- **Password:** choose **Change**. It answers **Password changed**, or **Password set** if you had none. Other browsers are signed out.
- **Google and Apple:** add as many accounts as you like, and remove them again. [Ways to sign in](server-signin) has this, the **Recovery email** and signing in without a password.
- **Second step:** choose **Set up**, scan the picture with an **Authenticator app** and type the code it shows. Then **Copy codes** and choose **I saved them**. Each code signs you in once if the phone is lost.

When you do something that lasts, such as adding a device, it says what will happen and waits for **OK**. Changes to sign-in, people and email are [confirmed](server-signin#confirming-changes) with Google, a PIN or whatever else you choose.

## People

Only admins see **Settings**, **People**.

1. Choose **Add person** and type a username.
2. Choose how they sign in: **Invitation** makes a link for them that works once, or type a password for them. **Invitation for …** shows the link again.
3. Choose **Add folder** for each folder they may open, and whether they can view, edit or share. Admins can open every folder.

Open a person to change this. **Can sign in** turns them off and on without losing anything. **Set a new one** gives them a new password under **New password for …**, for someone who forgot theirs. If they lost their phone, **Turn off the second step of …?** lets them in with the password alone. **Remove …** takes them off the server. No file is deleted.

If a folder is mounted read-only in the container, nobody can edit it, whatever is set here. The person's page says so.

## The server itself

All of this is under **Settings**, for admins.

### Folders

**On this server** has a switch for each folder in the container's data folder. A folder that's off can't be opened, searched or shared by anyone. **Folders** also takes names to leave out everywhere, one on each line, such as `*.tmp`.

### Folders from another NAS

A NAS or computer without {app} can show its shared folders here too. Under **From another NAS**, choose **Add a folder**. In **Add a folder from another NAS**, type its address and a username there. **Find shared folders** lists what it shares. Under **More** are the port and the folder to start in. One with {app} on it needs none of this: sign in there, and it is one of your devices.

### Storage and index

It shows how much there is in each folder and by **Kinds of files**. The **Index** is what the search uses. **Last scan** says when all folders were read, or **Scanning now**. Choose **Scan now** if something is missing; it answers **Scanning every folder**. If **Changes made by other programs** says **Shown after a scan**, this disk can't report changes, and new files from other programs show up after the next scan.

### New links

How long links last unless you choose something else, and the largest file people can send.

### Addresses

**For your devices and this app** is the address from the container's settings. The address for links and for everyone outside goes into links and QR codes. The address at home is what devices use on your own network, so that files don't go through the proxy.

**Also open from outside** opens two things under every address of the server: this app, and AI keys. Without it, only the links work there.

### Direct connections

Two devices away from each other try to find a direct way. For that, someone outside has to tell each one its own public address:

- **Own port:** the server does it itself on port 3478 (UDP). Forward that port in your router. **Reached from outside** says **Not yet** until the first device came through.
- **With a helper:** another server does it. Type it as `stun.example.com:3478`. **Helper answers** says whether it works, and **Check** tries it now.
- **Off:** everything between devices away from home goes through your server.

Paired phones can be reached without opening a port in the router. **Now** says whether that works at this moment.

### Google, Apple and email

Under **Signing in**, **For everyone on this server**, admins choose [what everyone needs to sign in](server-signin#for-everyone-on-this-server). Choose **Google sign-in** or **Apple sign-in** there and follow [the steps for Google and Apple](burrow-connect#google-and-apple-for-usernames). **Email** is [the mail server](server-signin#email) for recovery emails.

### Name of this server

Under **About**. **Rename this server** changes what everyone sees on their devices.

### A proxy that isn't named

If a line on top of Settings says that a proxy isn't named, everyone who comes through it counts as one visitor, and one person's wrong passwords can lock out the others. Choose **Copy line** and add the line to the container's settings.

## Scripts

A key made under **AIs** works for scripts as well if you choose it there and turn on **Scripts can use it too**. The [API page](api) has the calls.

## Phones with the older app

A phone with the {server} app that was paired before goes on working. It shows under **Devices**, **Paired phones**, and **Remove** takes it off. New phones get {app} and sign in.

## If something goes wrong

| Message | What to do |
|---|---|
| The server didn't answer. | Check that you're online, then try again |
| The server doesn't answer. | The page tries again by itself. If it stays, look whether the container runs |
| That device didn't answer. | It went off or to sleep. Try again when it's on |
| This couldn't be read | Choose **Try again** |
| Settings couldn't be read | The same |
| That key is wrong. | The setup key is in the container's log. Copy it again |
| … has a folder … already | Choose another folder, or another name |
| Missing from … | One of your devices is off, so its results aren't in the list |
| this link takes … in all, and that would make it … | The limit of the link is reached. Raise it in **Links** |
| it is just stopping; try again in a moment | A copy takes a second to stop. Try again |
| that copy isn't there any more | It ended, or was removed in another window |
| choose own, helper or off | Said to scripts that set direct connections |
| type the helper as a name and a port, like stun.example.com:3478 | As it says |
| sort must be sender or day | Said to scripts that make links |
| … is on | The switch is on. That's the answer to turning it on |
| Saved | The same for a field |
| the connection keeps breaking off | The device goes on and off all the time. Start the copy again when it stays on, with **Copy what's missing** |
| the device can't read that file to its end | The disk of that device can't read this one file, or something keeps it to itself. The others arrive. Open the file there, then copy again with **Copy what's missing** |
| the file arrived damaged; it is sent again | Nothing to do. If it keeps happening, check that device's disk and memory |
| the other device gave an answer that makes no sense | Update {app} on that device |
| choose a folder to copy into | Open a folder first. A whole device can't be the target |
| a folder can't be copied into itself | Choose a folder outside of it |
| too many copies are under way; let some finish first | Wait for one of them, or **Cancel** it |
| it was changed while it was being copied | Someone keeps writing to that file. Close it there, then copy it again |
| one file after another couldn't be copied: … | The reason follows. Often the disk is full or the folder is read-only |
| the connection to … keeps breaking off | Check that device's network, then start again |
| … was away for too long | The device was off for more than a day. Turn it on and start again |
| … isn't on your account any more | It was removed. [Add it again](burrow-devices) |
| the other device no longer has the part that was sent | Start the copy again |
| That copy isn't there any more. | It ended, or the NAS was restarted. Look in the target folder |
