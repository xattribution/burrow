---
title: One server for your files and all your devices
about: One more line turns your {server} into the server your computers and phones sign in to. Same container, same username and password, and every device's folders in one place.
for: server, computer, android
words: BURROW_SERVE_CONNECT, serve connect, one container, self hosted netspline, own server on nas, connect server on truenas, add line to yaml, websockets support, migrate, switch from burrow-connect, separate connect server, downgrade, go back, connect.db, home address, trust, who can see my files, preview image
related: burrow, burrow-web, burrow-devices, burrow-users, trouble-signin
---

If you have {server} already, there's no second container to run and no new account to make. Your container also becomes the server that {app} signs in to. Then:

- the browser shows the folders of the NAS **and** of your computers, and searches all of them
- {app} on a computer shows the NAS as a device, also on [the drive](drive)
- everyone with a username on the NAS has devices of their own that nobody else sees

Share links, file drops, paired phones, tokens and the address you use at home stay as they are.

## Turn it on

You need a name for it that's different from the one your share links have, such as `netspline.example.com`.

1. **Give the name to your proxy.** Make a proxy host [like the one for your links](burrow#open-it-to-the-internet): scheme `https`, port `47824`, the same lines under **Advanced**. Also turn on **Websockets Support**. Check that the proxy's address is in `BURROW_TRUSTED_PROXIES`. With a Cloudflare tunnel, [do this instead](cloudflare-tunnel#add-the-two-addresses).
2. **Add the line** under `environment:` in the container's settings, and start it again:

   ```
   BURROW_SERVE_CONNECT: https://netspline.example.com
   ```

3. At home, open `https://<address of the NAS>:47823` and choose **Settings**. **Connect** shows the address. Under **Home address for phones and computers**, type the address you're on now, so that devices at home don't go through the proxy.

   ![Settings with the address under Connect, the button Show devices, and the home address](web-connect)

4. Turn on [two-factor sign-in](burrow-users#two-factor-sign-in). This address takes sign-ins from the internet, and whoever has your password could add a device.

Now open `https://netspline.example.com` and sign in with the username and password you have. You see [all your files](burrow-web). Next, [add a computer or a phone](burrow-devices).

## If you ran a separate Connect server before

Accounts don't move over. Sign out on each device, stop the old server, lead its name to port 47824 with scheme `https` as above, and sign in again. Your files aren't touched. A device you forgot says that the server doesn't recognize it: sign out and in there. Keep the old server's data until everything works.

The [separate server](own-connect) is still the right one if you have no NAS, or want links that come straight from a computer.

## Go back

Take the line out and start the container again. Devices then can't sign in here any more, and everything else goes on. The accounts wait in the state folder until you add the line again.

Going back to an older version of {server} works too. It ignores the line. Computers and phones that were on your account show up there as paired phones. Remove the ones you don't want to have access.

## Back it up

The whole state folder is the full backup. `burrow backup x.db` also writes `x.connect.db` with the accounts and their device lists. The NAS's own keys are in `connect/users` in the state folder and only there.

After you put an older copy back, look through **Devices**: one you removed since then can be on the list again, until a device that knows better connects.

## What happens behind it

The Connect server runs inside {server}, on the same port. The name in the address decides: under the new one you get the web UI and the sign-in for devices, under every other name what was there before.

Each username is one account. The NAS is the first device on it, and can let others in. That's why you can approve a new device in any browser and don't need a second one.

## Who you trust

Between two of your devices everything stays encrypted on the way, and each one checks the signed list of devices itself. But here **the server is one of your devices**, and that's a difference from a server someone else runs:

- Whoever controls the NAS, or gets its state folder, can add a device to any account and reach the folders people share from their computers.
- An admin has no button for that, but can set a new password for a person and sign in as them.
- A stolen password opens the NAS from the internet. So use two-factor sign-in.

The page that signs in a device says so: **This server is a NAS. Whoever runs it can reach the folders you share on this device.**

## Limits

- Links are made for files on the NAS. To share something from a computer, copy it to the NAS first, or make the link in {app} on that computer.
- Google and Apple can't be used to sign in here.
- Two people can't share one account or see each other's devices. Give both [access to the same folders](burrow-users#folder-access) on the NAS.
- It can't be on another server's account at the same time.
- Away from home, files go through the NAS and your internet connection there.

## If something goes wrong

If this part can't start, your files, links and phones work as before. **Settings** says **Connect didn't start.** and why:

| Message | What to do |
|---|---|
| BURROW_SERVE_CONNECT must look like https://connect.example.com, not … | Write the address with `https://` and nothing after the name |
| it needs the public port, which BURROW_PUBLIC_ADDR turns off | Take `BURROW_PUBLIC_ADDR` out of the container's settings |
| this Burrow is on an account at … already. Remove it there on another device first | It joined another server as a device. Remove it there, then start the container again |
| this Burrow is told to join another server's account. Remove BURROW_JOIN to use its own | Take out the line `BURROW_JOIN` |
| Connect didn't start. Look under Settings on the home address. | This is what the new address says. Open port 47823 at home to see the reason |
| this NAS is still setting up your account; try again in a minute | It has only started. Wait, then try again |
| The NAS is still setting up this account. Try again in a minute. | The same |
| the folder with this NAS's keys was lost | `connect/users` is missing from the state folder. Put it back from a backup, or [set a new password](burrow-users#when-a-password-is-lost-or-stolen) for the person, which begins a new list of devices |
| the connection can't be upgraded | Said by a device: a proxy in between doesn't pass WebSockets on. Turn on **Websockets Support** |
| a proxy in between doesn't pass the WebSocket on | The same |
| nothing comes through the tunnel | The same |
| the account of mara: … | It couldn't be opened. The reason stands behind it, also in the log |
| couldn't sign out the devices of mara yet: … | It tries again by itself every few seconds. Until then those devices can't connect |

| What you see | What to do |
|---|---|
| The new address shows the page of the old server, or an error of the proxy | The proxy still leads to the old port. It has to be `https` and `47824` |
| Devices connect and drop again and again | Turn on **Websockets Support** in the proxy and set `proxy_read_timeout 3600s` |
| Files at home are slow | Set the home address as in step 3 |
| It goes round between two pages when you sign in | Open the address anew in a fresh tab. Check that the proxy passes the name on unchanged |
