---
title: Add a NAS or server
about: Put the folders of a NAS or a Linux server on all your devices. {app} makes a setup file for Docker, and you start it there.
for: computer
words: nas, synology, truenas, qnap, unraid, docker, docker compose, container, home server, linux server, raspberry pi, compose.yaml, headless, truenas scale
related: join-code, devices, trouble-reach
---

It becomes one more device on the account you have. If it should be your own server too, with a file manager in the browser, set up [{server}](burrow-connect) instead.

You need a NAS or server that runs Docker on a 64-bit Intel, AMD or ARM processor, and a computer with {app}. Nothing has to be opened on your router.

## Make the setup file

1. On your computer, open **Devices** and choose **Add device**.
2. Choose **NAS or server**.
3. Choose **Make the setup file**.

   ![The window Add a device, set to NAS or server](nas-kind)

4. Choose **Copy setup file**.

   ![The setup file and the button Copy setup file](nas-file)

## Start it on the NAS

1. Make a folder for it on the NAS and save the text there as `compose.yaml`.
2. Make two folders next to it, `state` and `drop`.
3. Set `user:` to the user and group that own your files. `stat -c '%u:%g' /path/to/folder` shows both. The two folders from step 2 have to belong to the same user.
4. Under `volumes:`, change the last line to a folder of yours and add one line for each other folder. The name after `/data/` is what you see in {app}:

   ```
   volumes:
     - ./state:/state
     - ./drop:/drop
     - /mnt/tank/photos:/data/Photos
     - /mnt/tank/films:/data/Films:ro
   ```

   `:ro` at the end makes a folder read-only: your devices can open its files and not change them.
5. In that folder, run `docker compose up -d`.

Within a minute the NAS shows up under **Devices**, with the folders you listed.

> **Do this within an hour.** The file holds a [join code](join-code) that works once and for an hour. After the NAS has joined, delete the line `BURROW_JOIN`: it isn't needed again.

## Make it faster at home

Add two lines under `environment:`, with the NAS's own address, then run `docker compose up -d` again:

```
BURROW_NAME: Attic NAS
BURROW_LAN_URL: https://192.168.1.20:47823
```

The first is the name your devices show. With the second they connect straight to it at home. Without it, a container only knows its inner address, so they may take the longer way through {connect}.

If the NAS is in Tailscale or another VPN too, put both addresses there with a space in between: `https://192.168.1.20:47823 https://100.101.102.103:47823`.

## Update it

In the folder with `compose.yaml`, run `docker compose pull && docker compose up -d`. Everything it knows is in `state`, so it stays on your account.

## What happens behind it

The container runs {server}, the open-source program {app} is built on. It joins your account with the code, keeps its key in `state`, and holds a connection to {connect} open, so your devices find it from anywhere.

Everything mounted under `/data` when it first joins is shared with all your devices. So mount what you want to share and nothing else.

## Limits

- A NAS can't add, approve or remove devices, and it has no [drive](drive).
- A folder you mount after it has joined isn't shared by itself.
- An account can't be reached through the NAS alone. Keep a [recovery code](recovery-code).
- Don't use one `state` folder for two containers.

## If something goes wrong

Look at `docker logs burrow` first. It names the problem.

| What you see | What to do |
|---|---|
| The NAS doesn't show up | The code may be too old. Make a new setup file, replace the line `BURROW_JOIN`, and run `docker compose up -d --force-recreate` |
| Permission denied on `/state` | The folder `state` has to belong to the user in `user:` |
| Folders are there, but empty or not readable | That user may not read them. Change `user:`, not the files |
| Port 47823 is in use | Another copy may be running. `docker ps -a` lists them |
| It's there at home and slow | Set `BURROW_LAN_URL` as above |
