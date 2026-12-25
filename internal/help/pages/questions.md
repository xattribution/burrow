---
title: Questions people ask
about: Short answers about what {app} is, what it isn't, and what it can't do. Each one links to the page that says more.
for: computer, android
words: faq, frequently asked questions, what is this, common questions, can i, does it, alternative, compare, what can it do, limitations, is this a backup, sync folders between two computers, sync between computers, let people upload, receive files from someone, file request, upload link, family account, share with family, go out of business, shut down, add my wife, port forwarding
related: how-it-works, start-computer, plan
---

## What is {app}?

A way to open the files on your computers and your NAS from all your devices. You choose folders, and they show up in the app, on [a drive](drive) and [on your phone](phone-files). The files stay where they are. They aren't uploaded to a cloud.

## Is it a backup, or like Dropbox, OneDrive or Google Drive?

No. Those keep a copy on their servers. {app} opens the original on your device. So there's no storage to pay for, but if a disk breaks, what was only on it is gone. Keep a second copy of what matters. The one thing it copies by itself is [the photos and folders of your phone](phone-sync), to a computer or NAS you choose.

## Is it free?

{connect} costs money after a free trial. On your home network everything works without a plan. [Your plan](plan) has the details. If you [run the server yourself](own-connect), there's nothing to pay.

## Is there an app for iPhone or iPad?

Not now. There's one for Android phones and tablets. On an iPhone or iPad (iOS) you can open [a link](open-link) in the browser, which needs no app.

## Can my family use it?

Yes, on one account: your wife, husband, children, or roommates. Everyone whose device is on it can open, change and delete files in every folder shared there, so share only what the whole household may see. To hide a folder from them, don't share it. An account can't have multiple users, each with their own rights. On your own server, everyone can have [a login of their own](own-logins#invite-someone), with devices nobody else sees. On [a NAS that is your server](burrow-connect), you also choose [which folders each person may open](burrow-users#folder-access). For a friend, or anyone else, [make a link](make-link).

## Can someone send me files, or upload to my folder?

Yes. [Make a link for receiving files](transfers), of any size and into a folder you choose. They need no account. Someone who opens an ordinary link can only look and download. For a device that's on your account, use [Upload](upload). A self-hosted {server} server also has [file drops](burrow-links#let-someone-send-you-files), which are upload links.

## Does it keep folders on two computers in sync?

No. Both computers open the same file, on the one it's on, so there's nothing to sync. If you want a copy on both, copy the folder over [the drive](drive). Only [the phone](phone-sync) can keep a folder the same as one on another device.

## How do I copy or move files between devices?

On [the drive](drive), copy them from one device's folder to another's. In the app, download them and [upload](upload) them to the other device. On the phone, [Copy to and Move to](phone-files#copy-between-devices) reach every device.

## Is there a limit for the size of a file?

{app} sets none. The device that gets the file needs room for it. A big film takes a while if your home connection sends slowly. What goes through {connect} counts toward [the data limit](plan#what-counts-toward-the-limit).

## Does it work without internet?

On the same network, yes: devices that are on your account already find each other at home. Signing in, adding a device, links and anything from away need the internet.

## Do I have to open a port, or change my router or firewall?

No. Your devices connect outward, over HTTPS on port 443. There's no port forwarding. Only the person who [runs their own server](own-connect) opens a port, on that server.

## Does it work with a VPN or Tailscale?

Yes. If two devices reach each other through one, {app} uses that way and shows it as **Tailscale** or **VPN**. At home it takes the home network all the same, and if the VPN is slower than {connect}, it takes that. If a VPN blocks devices in your home from each other, they take [another way](devices#what-the-connection-means). A NAS that runs {server} can also [join your Tailscale network by itself](tailscale).

## Is there two-factor sign-in (2FA)?

Turn it on at Google or Apple: that's where you sign in. {app} adds its own step. A new device also needs [approval on a device you have](approve-device), so a stolen password alone doesn't open your files. A username and password on your own {connect} server have no second factor, only that approval. If [your server is a NAS](burrow-users#two-factor-sign-in), they do.

## Can I log in with a username or email address and a password?

Yes, on [your own Connect server](own-connect), or one that someone runs for you. The page [Sign in with a username and password](password) shows how. The server {app} comes with, if it has one, only takes Google or Apple.

## How do I change my email address?

The address shown is the one your account at Google or Apple has. If you change it there, {app} takes the new one the next time you sign in. A hidden Apple address (Hide My Email) works too. Google and Apple make two separate accounts here, so to switch from one to the other, sign out on each device and start again.

On a server with usernames and passwords you can [add a username](password#add-a-username-to-the-account-you-have) to the account you have. A username itself can't be changed.

## Can I control another computer with it?

No. It opens files. It isn't a remote desktop, and it can't switch a computer on or off, or print there.

## Can I watch my films on a TV?

There's no app for a TV and no casting (Chromecast, AirPlay). If your TV has a browser, open [a link](make-link) there. Subtitle files aren't shown with a film. Open it in a player such as VLC from [the drive](drive) for that.

## Does it show HEIC and RAW photos?

They're listed and you can download them, but the app has no preview for them. Pictures from an iPhone are often HEIC. [What opens in the app](open-files#look-at-a-file) lists the others.

## Can I open and edit Word and Excel files?

Yes, with your own programs: open them on [the drive](drive), edit, and save. {app} has no editor of its own, and two people shouldn't edit the same file at once.

## Is there an older version of a file?

Sometimes. If a file was replaced on the drive, from a phone or by an AI, the version before is in [Recently deleted](recently-deleted) for 30 days. There's no full history.

## Is there another language than English?

Not now. The app and these pages are in English, not in Spanish, French, German or others.

## How do I update {app}?

On a computer, download the new version from the website of the server you use and install it over the old one. Your sign-in and folders stay. For a phone see [the app](phone-settings#the-app), for a NAS [update it](add-nas#update-it).

## What if the company goes out of business?

Nothing happens to your files. They're on your devices. At home {app} goes on working, and you or someone you trust can [run the server](own-connect).

## Who do I contact for support, a refund or a bug report?

The person or company that runs the server you use. The address is on the **Privacy** page of its website. Name the version, which is under **Settings**, and [the exact message](trouble-reach). Don't send your recovery code or a join code to anyone.
