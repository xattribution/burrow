# Netspline

Open the files on your NAS and computers from any of your devices, wherever you are. They stay on your own disks.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/pictures/files-dark.webp">
  <img src="docs/pictures/files-light.webp" alt="Netspline in the browser: the newest photos and documents, and below them the folders of a NAS and a laptop">
</picture>

[Get started](#get-started) · [Download the apps](https://github.com/xattribution/netspline/releases) · [Questions](#questions) · [Docs](docs/README.md)

**It's early.** Few people have tried it so far. Keep a backup of your files, as you should anyway.

## What you can do with it

- **See everything in one place.** The folders of your NAS and computers show up side by side, and one search covers them all.
- **Work with files as usual.** On Windows and Mac, Netspline adds a drive to Explorer and Finder.
- **Send a link** to a file or folder. It can end after a week, ask for a password, or open only for certain people.
- **Receive files** of any size. The other person needs no account.
- **Back up your phone's photos** to your own NAS or computer.
- **Give family members a login** and choose the folders each of them sees.
- **Let an AI read a folder,** if you want that. It is off until you turn it on.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/pictures/link-dark.webp">
  <img src="docs/pictures/link-light.webp" alt="A photo folder with a finished share link beside it: who can open it, when it ends, password, download limit, and a QR code">
</picture>

## How it works

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/pictures/how-dark.svg">
  <img src="docs/pictures/how-light.svg" width="720" alt="Drawing: the files stay on the NAS and the computer at home. A phone, a laptop and someone with a link reach them from outside, encrypted">
</picture>

1. You run **the server** on a NAS or computer that is always on. It shows your folders in the browser.
2. You install **the app** on your other computers and your phone and sign in to your server.
3. When you open a file, it comes from the device it's on, not from a copy in a cloud. At home it stays in your home network.

## Get started

You need a NAS or computer with Docker. It takes about ten minutes.

### On TrueNAS

1. Find out who owns your files. Open **System**, **Shell** and run this with your own folder:
   ```bash
   stat -c '%u:%g' /mnt/tank/files
   ```
2. Open **Apps**, **Discover Apps**, the three dots, **Install via YAML**. Call the app `netspline` and paste the text of [this file](deploy/truenas-app.yaml).
3. Change the two lines marked `CHANGE`: the numbers from step 1, and the folder that holds your folders. Choose **Save**.
4. Open the app's log and copy the **setup key**.
5. Go on with [the first visit](#the-first-visit).

### On another NAS or computer with Docker

1. On Linux, run this with the folder that holds your folders:
   ```bash
   curl -fsSL https://raw.githubusercontent.com/xattribution/netspline/main/install.sh | sudo bash -s -- install /path/to/your/files
   ```
2. It prints an address and a **setup key**. Go on with the first visit.

Synology, Portainer or Dockge? [Paste a file instead](docs/install.md#pasting-a-compose-file).

### The first visit

1. Open `https://<address of the server>:47823` in a browser at home. It warns you, because your server made its own certificate. Continue anyway.
2. Type the setup key.
3. Choose a username and a password, and the folders to show.

Your files are there.

### Away from home, and in the apps

For this, your server needs an address. **Tailscale** is the easy way: a free private network between your own devices, with nothing to open on your router. [Set it up in six steps](docs/reach.md#tailscale).

If anyone should be able to open your links, use [a domain of your own](docs/reach.md#own-domain-and-reverse-proxy) or [Cloudflare Tunnel](docs/reach.md#cloudflare-tunnel).

Then add your devices:

1. Install the app from the [releases page](https://github.com/xattribution/netspline/releases):

   | | Needs |
   |---|---|
   | **Windows** | Windows 10 or later |
   | **Mac** | macOS 26 or later |
   | **Android** | Android 10 or later |

2. Choose **Use my own server** and type the address.
3. Sign in and choose **Add this device**.
4. On a computer, choose the folders you want to open from your other devices.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/pictures/phone-dark.webp">
    <img src="docs/pictures/phone-light.webp" width="460" alt="The Android app: the folders of a NAS and a PC, and a photo backup that runs after new photos, only on Wi-Fi">
  </picture>
</p>


## Questions

**Where are my files?** Where they were. Netspline shows them and makes no copy in a cloud.

**What if the server or a computer is off?** Its files can't be opened until it's back. Devices that are signed in still reach each other at home without the server. Away from home they need it.

**Is it private?** What goes between your devices is encrypted from end to end. A link opens in any browser, so whoever has it can open it, unless you add a password or name the people. [What is protected, and what isn't](docs/security.md).

**What does it cost?** Nothing. You run it yourself. A domain costs a few dollars a year if you want one.

**Is it a backup?** No. A file is only as safe as the disk it's on. Deleted files can be brought back for 30 days.

**What doesn't work yet?** There is no app for iPhone and iPad (the browser works), and none to download for Linux desktops. A phone's own files can't be opened from other devices. Two computers can't keep a folder in sync.

**How do I update?** [One command or one click](docs/install.md#update). Settings, people and links stay.

**I'm stuck.** Look at [Something doesn't work](docs/install.md#something-doesnt-work), then [open an issue](https://github.com/xattribution/netspline/issues/new/choose).

## Read more

- [Manual](internal/help/pages): every feature, step by step. Your server has it with pictures at `/help`.
- [Docs](docs/README.md): installing, reaching it from outside, settings, security, AIs
- [Build it yourself](docs/build.md) · [Contribute](.github/CONTRIBUTING.md) · [Report a security problem](.github/SECURITY.md)

The source is public, but no license has been chosen yet.
