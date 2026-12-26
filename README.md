<p align="center"><img src="docs/pictures/icon.svg" width="72" alt=""></p>

<h1 align="center">Netspline</h1>

Netspline lets you open the files on your NAS and your computers from your phone, your laptop or any browser, at home and away. You run it yourself on a NAS or a computer that stays on, and your files stay on the disks they are on now. It is at an early stage and few people have tried it so far, so keep a backup of your files.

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

The folders of your NAS and computers appear next to each other, and one search covers all of them. On Windows and Mac you can also open them in Explorer and Finder. The Android app can back up your phone's photos to the NAS or to a computer.

To share a file or folder, you make a link to it and choose when the link ends. Anyone who has the link can open it, unless you add a password or name the people it is for. Other people can also send you files of any size without having an account.

You can give family members their own login and choose which folders each of them sees. An AI assistant can use some of your folders too, if you turn that on.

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

The server is a program that runs on your NAS or on a computer that is always on. Once it is running, you can open your folders in any browser at home. The app for your phone and your other computers opens the same folders, and on a computer you can add folders from that computer as well.

When you open a file, it comes from the device it is stored on, so that device has to be on. If only the server is off, your phone and computers still find each other at home, but not from outside.

What the apps send between your devices is encrypted, so nobody on the way can read it. The [security page](docs/security.md) explains what is protected and what isn't.

## Get started

You need a NAS or a computer that stays on and has Docker, which is a common way to run programs on a server. TrueNAS has it built in, and Synology calls it Container Manager. The setup takes about ten minutes.

First find the path of the folder that contains the folders you want to see, such as *Photos* and *Documents*. The steps use `/mnt/tank/files` as an example, so put your own path in its place.

### TrueNAS

1. Open **System**, **Shell** and run this with your folder. Note the two numbers it prints, such as `1000:1000`, which say who owns the files.
   ```bash
   stat -c '%u:%g' /mnt/tank/files
   ```
2. Open [this file](deploy/truenas-app.yaml) and copy all of it with the copy button above it.
3. Open **Apps**, **Discover Apps**, the three dots next to **Custom App**, **Install via YAML**. Type `netspline` as the name and paste the file.
4. In the two lines marked `CHANGE`, put in your two numbers and your folder, and save.
5. On the **Apps** page, choose **netspline**. Under **Workloads**, open the log and copy the **setup key**.

### Linux with Docker

Run this in a terminal, with your folder at the end. It prints an address and a **setup key**.

```bash
curl -fsSL https://raw.githubusercontent.com/xattribution/netspline/main/install.sh \
  | sudo bash -s -- install /mnt/tank/files
```

There are also steps for [Synology](docs/install.md#synology) and for [Portainer and Dockge](docs/install.md#portainer-dockge-and-other-compose-tools).

### The first visit

1. In a browser at home, open `https://192.168.1.20:47823`, but replace `192.168.1.20` with the address you use to open your NAS.
2. The browser warns that the connection isn't private, because your server made its own certificate. Choose **Advanced** (in Safari, **Show Details**) and continue.
3. Type the setup key.
4. Choose a username, a password with at least 10 characters, and the folders to show.

At home, the same address also works in the browser on your phone and other computers.

### Your phone, and away from home

To use the apps, or to open your files away from home, your server needs an address that works from anywhere. There are two ways to get one:

- [Tailscale](docs/reach.md#tailscale) is the easier way. It is a free service that connects your own devices as if they were all at home, and only those devices can then open your files and links.
- With a domain of your own, such as `netspline.example.com`, other people can open your links too. It costs a few dollars a year and takes some experience with networks to set up, either with [your own proxy](docs/reach.md#own-domain-and-reverse-proxy) or with [Cloudflare](docs/reach.md#cloudflare-tunnel).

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

Netspline shows your files where they are, and it doesn't move them or back them up. It changes a file only when you do that yourself, or when a person or program you let in does. Deleted files stay in **Recently deleted** for 30 days. You can also set Netspline up so that it can [only read your files](docs/settings.md#what-it-may-change).

## What is missing

There is no app for iPhone and iPad yet, and no download for Linux desktops. You can't open the files on a phone from your other devices, and Netspline can't keep a folder in sync between two computers.

## Updates and help

You can [update](docs/install.md#update) Netspline with one command, or with a click on TrueNAS. If you [remove](docs/install.md#remove) it, your files stay where they are.

The [manual](docs/README.md#manual) explains every feature step by step, and your own server has it with pictures at `/help`. If something doesn't work, look at the [common problems](docs/install.md#something-doesnt-work) or [open an issue](https://github.com/xattribution/netspline/issues/new/choose). Please report security problems [in private](.github/SECURITY.md).

If you want to work on the code, read how to [build it](docs/build.md) and how to [contribute](.github/CONTRIBUTING.md).

## License

Netspline is free and open source under the [AGPL-3.0](LICENSE).
