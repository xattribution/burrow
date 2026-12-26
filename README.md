<p align="center"><img src="docs/pictures/icon.svg" width="72" alt=""></p>

<h1 align="center">Netspline</h1>

<p align="center">
Open the files on your NAS and computers from any of your devices, wherever you are.<br>
They stay on your own disks. Nothing is uploaded to a cloud.
</p>

<p align="center">
<a href="#get-started">Get started</a> · <a href="https://github.com/xattribution/netspline/releases">Download the apps</a> · <a href="#questions">Questions</a> · <a href="docs/README.md">Docs</a>
</p>

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/pictures/files-dark.webp">
    <img src="docs/pictures/files-light.webp" alt="Netspline in the browser: the newest photos and documents, and below them the folders of a NAS and a laptop">
  </picture>
</p>

**It's early.** Few people have tried it so far. Keep a backup of your files, as you should anyway.

## What you can do with it

- **See everything in one place.** The folders of your NAS and computers are side by side, and one search covers them all.
- **Work with files as usual.** On Windows and Mac you can have those folders in Explorer and Finder too.
- **Send a link** to a file or folder. It can end after a week, ask for a password, or open only for certain people.
- **Receive files** of any size. The other person needs no account.
- **Back up your phone's photos** to your NAS or a computer.
- **Give family members a login** and choose which folders each of them sees.
- **Let an AI assistant use a folder,** if you want that. It's off until you turn it on.

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/pictures/link-dark.webp">
    <img src="docs/pictures/link-light.webp" alt="A photo folder with a finished share link beside it: who can open it, when it ends, password, download limit, and a QR code">
  </picture>
</p>

## How it works

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/pictures/how-dark.svg">
    <img src="docs/pictures/how-light.svg" width="640" alt="Drawing: the files stay on the NAS and the computer at home. A phone, a laptop and other people with a link reach them from anywhere, encrypted">
  </picture>
</p>

- **The server** runs on your NAS, or on a computer that is always on. With it alone, you can open your folders in any browser at home.
- **The app** goes on your phone and your other computers. It opens the same folders, and you can add folders of those computers.
- When you open a file, it comes from the device it's on. No company keeps a copy in between.

## Get started

You need a NAS or a computer that stays on, with **Docker**. That's a common way to run programs on a server. TrueNAS has it built in, and Synology calls it Container Manager. Count on about ten minutes.

First, find **the folder that has your folders in it**, such as the one with *Photos* and *Documents*. In the steps it's called `/mnt/tank/files`. Yours has another name.

### TrueNAS

1. Open **System**, **Shell**. Type this with your folder and note the two numbers it prints, such as `1000:1000`. They say who owns the files.
   ```bash
   stat -c '%u:%g' /mnt/tank/files
   ```
2. Open [this file](deploy/truenas-app.yaml) and copy all of it, with the copy button above it.
3. Open **Apps**, **Discover Apps**, the three dots next to **Custom App**, **Install via YAML**. Type `netspline` as the name and paste.
4. Change the two lines marked `CHANGE`: your two numbers, and your folder. Save.
5. On the **Apps** page, choose **netspline**. Under **Workloads**, open the log and copy the **setup key**.

### Linux with Docker

1. In a terminal, run this with your folder at the end:
   ```bash
   curl -fsSL https://raw.githubusercontent.com/xattribution/netspline/main/install.sh \
     | sudo bash -s -- install /mnt/tank/files
   ```
2. It prints an address and a **setup key**.

Something else? There are steps for [Synology](docs/install.md#synology), and for [Portainer and Dockge](docs/install.md#portainer-dockge-and-other-compose-tools).

### The first visit

1. In a browser at home, open `https://192.168.1.20:47823`, with your server's own address in place of `192.168.1.20`. It's the one you open your NAS with.
2. The browser warns that this isn't private, because your server made its own certificate. Choose **Advanced** (in Safari, **Show Details**) and go on.
3. Type the setup key.
4. Choose a username, a password with at least 10 characters, and the folders to show.

Now you see your files. At home, this address works in every browser, on your phone too.

### Your phone, and away from home

The apps, and everything outside your home, need an address that works from anywhere. Choose one way:

- **Tailscale** is the easy one. It's a free service that connects your own devices as if they were all at home. Only they can open your files and your links. [Set it up in six steps](docs/reach.md#tailscale)
- **A domain of your own,** such as `netspline.example.com`, if other people should open your links. This takes some experience with networks. [With your own proxy](docs/reach.md#own-domain-and-reverse-proxy) or [with Cloudflare](docs/reach.md#cloudflare-tunnel)

Then, on each phone and computer:

1. Install the app from the [releases page](https://github.com/xattribution/netspline/releases). It needs **Windows 10**, **macOS 26** or **Android 10**, or later. On an iPhone, open the address in the browser instead.
2. Open it, choose **Use my own server** and type the address.
3. Sign in and choose **Add this device**.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/pictures/phone-dark.webp">
    <img src="docs/pictures/phone-light.webp" width="760" alt="The Android app: a folder of photos on the NAS, one photo with the button Share link, and a search across all devices">
  </picture>
</p>

## Questions

**Where are my files?** Where they were. Netspline shows them and doesn't move them.

**Can it damage my files?** It changes a file only when you, or someone or something you let in, does that. Deleted files wait 30 days in **Recently deleted**. You can also let it [only read](docs/settings.md#what-it-may-change).

**Is it a backup?** No. A file is only as safe as the disk it's on.

**What if a device is off?** Then its files can't be opened. If only the server is off, your phone and computers still find each other at home, but not from outside.

**Is it private?** What the apps send between your devices can't be read by anyone on the way. A link works for whoever has it, unless you add a password or name the people. [What is protected, and what isn't](docs/security.md)

**What does it cost?** Nothing. A domain, if you want one, costs a few dollars a year.

**What doesn't work yet?** There is no app for iPhone and iPad, and none to download for Linux desktops. A phone's own files can't be opened from your other devices. Two computers can't keep a folder in sync.

**How do I update or remove it?** [Update](docs/install.md#update) with one command or one click. [Remove](docs/install.md#remove) it like any other app. Your files stay either way.

**Something doesn't work.** Look at [what to do](docs/install.md#something-doesnt-work), then [ask here](https://github.com/xattribution/netspline/issues/new/choose).

## Read more

- [Manual](docs/README.md#manual): every feature, step by step. Your server also has it, with pictures, at `/help`.
- [Docs](docs/README.md): installing, reaching it from outside, settings, security, AIs
- For developers: [build it](docs/build.md), [contribute](.github/CONTRIBUTING.md), [report a security problem](.github/SECURITY.md)

The source is public, but no license has been chosen yet.
