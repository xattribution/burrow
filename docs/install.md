# Installing and updating

[TrueNAS](#truenas) · [Install script](#install-script) · [Synology](#synology) · [Portainer, Dockge](#portainer-dockge-and-other-compose-tools) · [Apps](#apps) · [Update](#update) · [Back up](#back-up) · [Remove](#remove) · [Something doesn't work](#something-doesnt-work)

You need a machine that stays on, with Docker and a 64-bit Intel, AMD or ARM processor. Netspline itself takes about 130 MB.

You give Netspline one folder, and it shows the folders inside it. Files that are directly in that folder, outside any subfolder, don't show up.

## TrueNAS

The steps are on the [front page](../README.md#truenas).

Netspline reads and writes your files as the user in the line `user:`. If that user can't read a folder, Netspline can't either. In that case, change the number in `user:` and not your files.

If you add `:ro` after `/data`, nothing on the NAS can be changed through Netspline.

Its own data is in the volume `state`. An update keeps that volume, but deleting the app can delete it, so [make a backup](#back-up) before you do. If you want your snapshots to cover it, make a folder in a dataset that belongs to the user in `user:` and put its path in place of `state`, as in `- /mnt/tank/apps/netspline:/state`.

## Install script

The script works on Debian, Ubuntu, Raspberry Pi OS, Unraid and other Linux systems that have Docker with its Compose plugin.

```bash
curl -fsSL https://raw.githubusercontent.com/xattribution/netspline/main/install.sh \
  | sudo bash -s -- install /path/to/your/files
```

It makes a folder `netspline` in your home folder (on Unraid in `/mnt/user/appdata`), starts the server as your user, and prints the address and the setup key. The same command does other things when you replace `install` and the path with one of these:

| Command | What it does |
|---|---|
| `address https://…` | Sets the address [outside your home](reach.md) |
| `update` | Makes a backup and installs the newest version |
| `update sha-1a2b3c4` | Installs a certain version and stays on it until you run `update latest` |
| `backup` | Saves the settings, users and links in `netspline/backups` |
| `restore <file>` | Puts a backup back and keeps the database it replaces beside it |
| `status` | Shows whether it is running |
| `uninstall` | Removes the container, but keeps your files and Netspline's own folder |

You can change the ports and the folder in `.env`. For other changes, make a file `compose.override.yaml` next to it. Updates leave both files alone.

## Synology

You need DSM 7.2 with **Container Manager** from the Package Center. Nobody has tried these steps on a real Synology yet, so please [open an issue](https://github.com/xattribution/netspline/issues/new/choose) if one of them is wrong.

1. In **Control Panel**, **Terminal & SNMP**, turn on SSH. On a computer, run `ssh yourname@192.168.1.20` with the name and address you use for the NAS, and then `stat -c '%u:%g' /volume1/files` with your own folder. Note the two numbers it prints and turn SSH off again.
2. In **File Station**, make a folder `netspline` inside the shared folder `docker`.
3. In **Container Manager**, open **Project**, **Create**. Type `netspline` as the name, choose the folder you made, and choose **Create docker-compose.yml**.
4. Paste the text of [this file](../deploy/truenas-app.yaml). In the two lines marked `CHANGE`, put in the numbers from step 1 and your folder. Leave everything else as it is and finish the setup.
5. Open the log of the new container, copy the **setup key** and continue with [the first visit](../README.md#the-first-visit).

If you give it `/volume1` itself, it shows every shared folder of the NAS.

## Portainer, Dockge and other Compose tools

Paste [the same file](../deploy/truenas-app.yaml) as a new stack and change the two lines marked `CHANGE`. The setup key is in the container's log.

## The first visit

The address is `https://<address of the server>:47823`, and it has to start with `https`. The browser warns once, because the server made its own certificate.

The setup asks for the key from the log so that nobody else on your network can finish it before you. Until the setup is done, the server makes a new key each time it starts.

Netspline then scans your folders. A few thousand files take seconds, and 250,000 files took 27 seconds on our test machine.

## Apps

| App | Needs | Notes |
|---|---|---|
| Windows | Windows 10 or later | A setup program |
| Mac | macOS 26 or later | A disk image |
| Android | Android 10 or later | An APK file. Android asks once whether your browser may install apps |
| Linux desktop | | Not published yet, but you can [build it from the source](build.md#the-desktop-app) |
| iPhone and iPad | | Not published yet, but the browser works |

You can download the apps from the [releases page](https://github.com/xattribution/netspline/releases). In your own Netspline, **Devices**, **Add device** offers the version that matches your server. Windows may warn you, because few people have the program yet. Choose **More info** and check the publisher before you continue.

To update an app, install the new version over the old one. You stay signed in and keep your folders.

You can also add another NAS or server as a device. **Devices**, **Add device**, **NAS or server** makes a Compose file for it, and the manual has [the steps](../internal/help/pages/add-nas.md).

## Update

| Installed with | How to update |
|---|---|
| TrueNAS | **Apps**, your app, **Update**. If TrueNAS shows no update, run `sudo docker pull ghcr.io/xattribution/netspline:latest` in **System**, **Shell**, then stop and start the app |
| Install script | The command [above](#install-script) with `update` |
| Compose file | `docker compose pull && docker compose up -d` in its folder |

An update replaces only the container. Your files, settings, users, links and signed-in devices stay, and the new version updates the database when it starts. The version you have is at the end of **Settings**.

If you want to go back, put the tag of an older version, such as `sha-1a2b3c4`, in place of `latest` and start the container again. The older version ignores what the newer one added to the database. Versions up to 1.3.3 are at `ghcr.io/xattribution/burrow`.

## Back up

Netspline doesn't back up your files, so keep a second copy of them somewhere else.

For a full backup of Netspline itself, stop the container and copy its state folder. If you don't want to stop it, this command saves the settings, users, links, keys for AIs and the accounts of your devices:

```bash
sudo docker exec $(sudo docker ps -qf name=netspline) burrow backup /state/backup.db
```

It writes `backup.db` and, once your devices sign in at this server, `backup.connect.db`. Copy both out with `docker cp`. If you used the install script, its `backup` command does all of this. These backups don't contain the server's own keys (`connect/users`) or its place in your Tailscale network, which are only in the state folder. Keep your backups private, because they contain password hashes.

To restore a backup by hand, stop the container and put the file in place of the database in the state folder. Delete the `-wal` and `-shm` files next to it and start the container again. Then look through **Devices**, because a device you removed after the backup may be listed again.

## Remove

On TrueNAS, delete the app. With the install script, run its command with `uninstall`. With a Compose file, run `docker compose down` in its folder, or `docker compose down -v` if you also want to delete Netspline's settings.

Your files stay as they are. Each disk may still have a hidden folder `.burrow-trash` with the files that were deleted in the last 30 days. Take out what you need before you delete it.

## Something doesn't work

Look at the log first. You can see it with `sudo docker logs netspline`, or under **Logs** on the app's page in TrueNAS.

| What you see | What to do |
|---|---|
| No folders to choose in setup | The path before `:/data` is wrong or has no folders in it, or the user in `user:` can't read it |
| `couldn't open the database` | Make sure that the state folder belongs to the user in `user:` and that the disk isn't full |
| The setup key is refused | Use the last key in the log, because each start makes a new one |
| Nobody knows the password | Run `sudo docker exec $(sudo docker ps -qf name=netspline) burrow reset-password <username> --admin`, which prints a new password. It also turns off that person's authenticator app and signs them out everywhere |
| Port 47823 is in use | Change the first number of `47823:47823`, or `PORT` in `.env` |

Netspline used to be called Burrow. If you installed it back then, your container is named `burrow` and the script's folder is too, so use that name in the commands on this page.

The manual has more help with [reaching a device](../internal/help/pages/trouble-reach.md), [files](../internal/help/pages/trouble-files.md) and [signing in](../internal/help/pages/trouble-signin.md).
