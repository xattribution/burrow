# Installing and updating

[TrueNAS](#truenas) · [Install script](#install-script) · [Synology](#synology) · [Portainer, Dockge](#portainer-dockge-and-other-compose-tools) · [Apps](#apps) · [Update](#update) · [Back up](#back-up) · [Remove](#remove) · [Something doesn't work](#something-doesnt-work)

You need a 64-bit Intel, AMD or ARM machine with Docker that stays on. The image takes about 130 MB. Netspline shows the folders inside the one you name. A file that lies beside those folders doesn't show up.

## TrueNAS

The steps are on the [front page](../README.md#truenas). A few details:

- **Who owns the files.** Netspline reads and writes as the user in `user:`. If that user can't read a folder, neither can Netspline. Change the number, not the files.
- **Read-only.** Add `:ro` after `/data` and nothing on the NAS can be changed through Netspline.
- **Where its own data is.** In the volume `state`. An update keeps it, but deleting the app can delete it, so [back up](#back-up) first. To have it in a dataset that your snapshots cover, make a folder that belongs to the user in `user:` and put its path in place of `state`: `- /mnt/tank/apps/netspline:/state`.

## Install script

For Debian, Ubuntu, Raspberry Pi OS, Unraid and other Linux systems with Docker and its Compose plugin:

```bash
curl -fsSL https://raw.githubusercontent.com/xattribution/netspline/main/install.sh \
  | sudo bash -s -- install /path/to/your/files
```

It makes a folder `netspline` in your home folder (on Unraid in `/mnt/user/appdata`), starts the server as your user and prints the address and the setup key. Put another word in place of `install` for the rest:

| Command | What it does |
|---|---|
| `address https://…` | Sets the address outside your home: [Reaching it from outside](reach.md) |
| `update` | Takes the newest version, after a backup |
| `update sha-1a2b3c4` | Takes a certain version and stays on it. `update latest` follows new ones again |
| `backup` | Saves the settings, users and links in `netspline/backups` |
| `restore <file>` | Puts a backup back. The database it replaces is kept beside it |
| `status` | Says whether it runs |
| `uninstall` | Removes the container. Your files and Netspline's own folder stay |

The ports and the folder are in `.env`. For anything else, write a `compose.override.yaml` next to it. Updates leave both alone.

## Synology

Needs DSM 7.2 with **Container Manager** from the Package Center. These steps haven't been tried on a real Synology yet. If one is wrong, please [say so](https://github.com/xattribution/netspline/issues/new/choose).

1. In **Control Panel**, **Terminal & SNMP**, turn on SSH for a moment. From a computer, run `ssh yourname@192.168.1.20` with the name and address you use for the NAS, then `stat -c '%u:%g' /volume1/files` with your own folder. Note the two numbers and turn SSH off again.
2. In **File Station**, make a folder `netspline` inside the shared folder `docker`.
3. In **Container Manager**, open **Project**, **Create**. Type `netspline` as the name, choose that folder, and choose **Create docker-compose.yml**.
4. Paste the text of [this file](../deploy/truenas-app.yaml). Change the two lines marked `CHANGE`: the numbers from step 1, and your folder. Go through the rest without changes.
5. Open the new container's log and copy the **setup key**. Go on with [the first visit](../README.md#the-first-visit).

Netspline shows the folders inside the one you name. `/volume1` itself would show every shared folder of the NAS.

## Portainer, Dockge and other Compose tools

Paste [the same file](../deploy/truenas-app.yaml) as a new stack and change the two lines marked `CHANGE`. The setup key is in the container's log.

## The first visit

The address is `https://<address of the server>:47823`. It is always `https`. The browser warns because the certificate was made by the server itself. Accept it once.

Setup asks for the key from the log, so that nobody else on your network can finish it before you. Each start makes a new key until setup is done.

The first scan takes seconds for a few thousand files. 250,000 files took 27 seconds on our test machine.

## Apps

| App | Needs | |
|---|---|---|
| Windows | Windows 10 or later | Setup program |
| Mac | macOS 26 or later | Disk image |
| Android | Android 10 or later | APK file. Android asks once whether your browser may install apps |
| Linux desktop | | Not published yet. It can be [built from the source](build.md#the-desktop-app) |
| iPhone and iPad | | Not published yet. The browser works |

All of them are on the [releases page](https://github.com/xattribution/netspline/releases), and **Devices**, **Add device** in your own Netspline offers the version that fits it. Windows may warn while few people have the program. Choose **More info** and look at the publisher before you go on.

Install a new version over the old one. Your sign-in and folders stay.

**Another NAS or server** joins as a device: **Devices**, **Add device**, **NAS or server** makes a Compose file for it. [The steps](../internal/help/pages/add-nas.md).

## Update

Only the container is replaced. Your files, settings, users, links and signed-in devices stay, and the database is brought up to date when the new version starts.

| Installed with | Update |
|---|---|
| TrueNAS | **Apps**, your app, **Update**. If TrueNAS shows none, run `sudo docker pull ghcr.io/xattribution/netspline:latest` in **System**, **Shell**, then stop and start the app |
| Install script | The command above, with `update` |
| Compose file | `docker compose pull && docker compose up -d` in its folder |

Which version runs is at the end of **Settings**.

**Going back.** Every version has a tag of its own, such as `sha-1a2b3c4`. Put it in place of `latest` and start again. An older version ignores what a newer one added to the database. Versions up to 1.3.3 are at `ghcr.io/xattribution/burrow`.

## Back up

**Your files:** Netspline is no backup. Keep a second copy of them somewhere else.

**Netspline itself:** a full backup is its state folder, copied while the container is stopped. While it runs, this saves the settings, users, links, keys for AIs and accounts of your devices:

```bash
sudo docker exec $(sudo docker ps -qf name=netspline) burrow backup /state/backup.db
```

It writes `backup.db` and, once your devices sign in here, `backup.connect.db`. Copy both out with `docker cp`. The install script's `backup` does this for you. Two things are only in the state folder: the server's own keys (`connect/users`) and its place in your Tailscale network. Keep backups private. They hold password hashes.

To restore by hand, stop the container, put the file in place of the database in the state folder, delete the `-wal` and `-shm` files next to it, and start again. After that, look through **Devices**: one that you removed since the backup may be listed again.

## Remove

On TrueNAS, delete the app. With the install script, run its command with `uninstall`. With a Compose file, run `docker compose down` in its folder, and `docker compose down -v` to delete Netspline's settings too.

Your files stay as they are. Each disk may keep a hidden folder `.burrow-trash` with what was deleted in the last 30 days. Take out what you need, then delete it.

## Something doesn't work

Look at the log first: `sudo docker logs netspline`, or **Logs** on the app's page in TrueNAS.

| What you see | What to do |
|---|---|
| No folders to choose in setup | The path before `:/data` is wrong, has no folders in it, or the user in `user:` can't read it |
| `couldn't open the database` | The state folder has to belong to the user in `user:`, on a disk with room |
| The setup key is refused | Take the last one in the log. Each start makes a new one |
| Nobody knows the password | `sudo docker exec $(sudo docker ps -qf name=netspline) burrow reset-password <username> --admin` prints a new one. It also turns that person's authenticator app off and signs them out everywhere |
| Port 47823 is in use | Change the first number of `47823:47823`, or `PORT` in `.env` |

An install from before the program was called Netspline has a container named `burrow` and, with the script, a folder `burrow`. Use that word in the commands here.

More in the manual: [Reaching a device](../internal/help/pages/trouble-reach.md), [Files](../internal/help/pages/trouble-files.md), [Signing in](../internal/help/pages/trouble-signin.md).
