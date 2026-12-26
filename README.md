<p align="center"><img src="docs/pictures/icon.svg" width="72" alt=""></p>

<h1 align="center">Netspline</h1>

Sometimes the file you need is on the computer at home and you are somewhere else. Netspline lets you open the files on your home computers from your phone, your laptop or any browser.

Services such as Dropbox and Google Drive keep your files on a company's servers. Netspline does that job on a device you own, either a computer that stays on or a NAS, which is a small box with disks for storing files. There is no monthly fee, but you set it up and look after it yourself. Netspline is still new and few people have used it, so keep a backup of your files.

<p align="center">
<a href="#get-started">Get started</a> · <a href="https://github.com/xattribution/netspline/releases">Download the apps</a> · <a href="docs/README.md">Docs</a>
</p>

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/pictures/files-dark.webp">
    <img src="docs/pictures/files-light.webp" alt="Netspline in a browser, with the newest photos and documents at the top and the folders of a NAS and a laptop below them">
  </picture>
</p>

## What you can do with it

You see the folders of your NAS and your computers in one list and can search them all at once. On Windows and Mac they also show up in Explorer and Finder. If photos are filling up your Android phone, the app can copy them to the NAS or to a computer.

When a file is too big for an email, you can send a link to it instead, and you choose when the link stops working. Anyone with the link can open it, unless you set a password or allow only certain people. You can also make a link that lets other people send files to you, and they don't need an account for it.

Family members can have their own login, and you choose which folders each of them sees. If you use an AI assistant such as Claude or ChatGPT, you can [let it read some of your folders](docs/ai.md) too.

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/pictures/link-dark.webp">
    <img src="docs/pictures/link-light.webp" alt="A folder of photos next to the settings of a share link, which say who can open it and when it ends, with a QR code below">
  </picture>
</p>

## How it works

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/pictures/how-dark.svg">
    <img src="docs/pictures/how-light.svg" width="640" alt="A drawing of a NAS and computers at home, connected to a phone, a laptop and other people with a link, who can be anywhere">
  </picture>
</p>

The main part of Netspline is a program called the server, which runs on your NAS or on a computer that stays on. Once it is running, you can open your folders in any browser at home. The apps for phones and computers open the same folders, and the app on a computer can also add folders from that computer.

A file comes from the device it is stored on, so that device has to be on. When the server is off, the apps can still reach your other devices at home, but not while you are out.

What the apps send between your devices is encrypted. The [security page](docs/security.md) explains what is protected and what isn't.

## Get started

You need a NAS or a Linux computer that stays on, such as an old PC or a Raspberry Pi. It also needs Docker, a free program that installs and runs other programs. TrueNAS, a system for NAS boxes, has Docker built in, and on a Synology NAS it is called Container Manager. If you have never installed anything on a NAS or a Linux computer, you may want to wait until more people have tried Netspline, or ask someone to help you.

There are no steps yet for running the server on a Windows PC or a Mac, but you can add those computers later with the app. If those are all you have, the apps can also find each other through [a small rented server](deploy/connect/README.md), which takes more experience to set up.

Netspline shows the folders inside one main folder, for example the one that holds *Photos* and *Documents*. Files that aren't in one of those folders don't show up. You need the path of the main folder, which is its full address on the disk. The steps below use `/mnt/tank/files`, so put your own path there.

If you have a Synology, follow [these steps](docs/install.md#synology) and then continue with [the first visit](#the-first-visit). There are also steps for [Portainer and Dockge](docs/install.md#portainer-dockge-and-other-compose-tools).

### TrueNAS

1. Find the path of your main folder under **Datasets**. It begins with `/mnt/`, followed by the names you see there.
2. Open **System**, then **Shell**. Type this with your own path and press Enter.
   ```bash
   stat -c '%u:%g' /mnt/tank/files
   ```
   It prints two numbers, such as `1000:1000`, which show who owns the files. You need them in step 5.
3. Open [this file](deploy/truenas-app.yaml) and copy all of it with the copy button above it.
4. Open **Apps** and choose **Discover Apps**. Click the three dots next to **Custom App** and choose **Install via YAML**. Type `netspline` as the name and paste the file.
5. Two lines are marked `CHANGE`. Put your two numbers in the first one, and replace `/mnt/tank/files` with your path in the second. Then save.
6. On the **Apps** page, choose **netspline** and open the log under **Workloads**. It contains a **setup key**, which you type in on your first visit, so copy it.

### Linux with Docker

If the computer doesn't have Docker yet, [install it](https://docs.docker.com/engine/install/) first. Then run this in a terminal, with your own path at the end:

```bash
curl -fsSL https://raw.githubusercontent.com/xattribution/netspline/main/install.sh \
  | sudo bash -s -- install /mnt/tank/files
```

At the end, it prints an address and a **setup key**, which you need for the first visit.

### The first visit

1. In a browser at home, open the address of your server, which looks like `https://192.168.1.20:47823`. On Linux, it is the address that was printed. On a NAS, replace `192.168.1.20` with the address you use to open the NAS itself.
2. The browser warns you that the connection isn't private. This is expected, because your server made its own certificate, which is the file that shows a browser who a website is. Choose **Advanced** (in Safari, **Show Details**) and continue.
3. Type the setup key.
4. Choose a username, a password with at least 10 characters, and the folders to show. After you choose **Finish setup**, you see your files.

At home, the same address also works in the browser on your phone and other computers.

### Use the apps and open files away from home

The apps need an address for your server that also works outside your home, and so does your browser when you are out. You can get one in two ways:

- [Tailscale](docs/reach.md#tailscale) is easier to set up. It is a free service that connects your own devices as if they were all at home. The links you make then open only on those devices, so you can't send them to other people.
- With a domain, which is a web address you rent for a few dollars a year, other people can open your links too. You need some experience with networks to set it up, either with [your own proxy](docs/reach.md#own-domain-and-reverse-proxy) or with [Cloudflare](docs/reach.md#cloudflare-tunnel).

Once you have the address, do this on each phone and computer:

1. Install the app from the [releases page](https://github.com/xattribution/netspline/releases). It needs Windows 10, macOS 26 or Android 10, or later. On an iPhone, open the address in the browser instead.
2. Open the app, choose **Use my own server** and type the address.
3. Sign in and choose **Add this device**.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/pictures/phone-dark.webp">
    <img src="docs/pictures/phone-light.webp" width="760" alt="Three screens of the Android app, showing a folder of photos on the NAS, a single photo, and a search across all devices">
  </picture>
</p>

## What happens to your files

Netspline doesn't move your files or make a backup of them. They change only when you, or a person or program you gave access to, change them. Deleted files stay in **Recently deleted** for 30 days. You can also set Netspline up so that it can [only read your files](docs/settings.md#make-your-files-read-only).

## What is missing

There is no app for iPhone and iPad yet, and no download for Linux desktops. Your other devices can't open files that are stored on a phone, and Netspline can't keep a folder in sync between two computers.

## Updates and help

You can [update](docs/install.md#update) Netspline with one command, or with a click on TrueNAS. [Removing](docs/install.md#remove) it doesn't delete your files.

The [manual](docs/README.md#manual) explains every feature step by step. Your own server has the same manual with pictures if you add `/help` to its address. If something doesn't work, look at the [common problems](docs/install.md#something-doesnt-work) or [open an issue](https://github.com/xattribution/netspline/issues/new/choose). Please report security problems [in private](.github/SECURITY.md).

If you want to work on the code, read how to [build it](docs/build.md) and how to [contribute](.github/CONTRIBUTING.md).

## License

Netspline is free and open source under the [AGPL-3.0](LICENSE).
