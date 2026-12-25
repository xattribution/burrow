---
title: One server for your files and all your devices
about: One more line turns your {server} into the server your computers and phones sign in to. Same container, same username and password, and every device's folders in one place.
for: server, computer, android
words: BURROW_SERVE_CONNECT, serve connect, one container, self hosted netspline, own server on nas, connect server on truenas, add line to yaml, rename server, other domain, websockets support, migrate, switch from burrow-connect, client id, client secret, redirect address, invitation, link google, unlink, separate connect server, downgrade, go back, connect.db, home address, trust, who can see my files, preview image
related: burrow, server-app, burrow-devices, ai-share, trouble-signin
---

If you have {server} already, there's no second container to run and no new account to make. Your container also becomes the server that {app} signs in to. Then:

- the browser shows {app}, [the same app as on your computers](server-app), with the folders of the NAS **and** of your computers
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

3. At home, open `https://<address of the NAS>:47823` and choose **Settings**, **Addresses**. **For your devices and this app** shows the new address. Your devices are told the address you're on now, so at home they don't go through the proxy. If the NAS is in Tailscale too, open it once at that address, such as `https://100.101.102.103:47823`. What it learned that way is listed under **Found by itself**. Or write the addresses into **Addresses at home and in a VPN** yourself, one on each line.

   ![Settings, Addresses: the address for devices, the one for links, and those at home](web-connect)

4. Turn on [the second step](server-app#your-sign-in). This address takes sign-ins from the internet, and whoever has your password could add a device.

Now open `https://netspline.example.com` and sign in with the username and password you have. You see [all your files](server-app). Next, [add a computer or a phone](burrow-devices).

## The browser at home

The apps find the short way by themselves. A browser at `https://netspline.example.com` goes where that name leads, so through Cloudflare or your router even from the next room. An address with numbers would be shorter, but no certificate fits it, and Google and Apple don't work there.

If your proxy is at home and has a certificate for the name, let the name lead to it inside your network: add a DNS entry for `netspline.example.com` with the proxy's home address, such as `192.168.1.5`, in your router, Pi-hole or AdGuard Home. Outside nothing changes. With a Cloudflare tunnel alone there is no such proxy, so you'd need one first.

## Google and Apple for usernames

An admin sets this up once, under **Settings**, **Signing in**, **For everyone on this server**, **Google sign-in**:

1. Open the [Google Cloud console](https://console.cloud.google.com/auth/clients), make a project and an OAuth client of the type **Web application**.
2. Copy the redirect address from Settings into **Authorized redirect URIs**. It looks like `https://netspline.example.com/signin/google/callback`.
3. Put the client ID and the client secret into Settings and choose **Save**. The secret is stored encrypted and never shown again.
4. If people should be able to sign in [without a password](server-signin#without-a-password), also turn on **Session age claims** in the Google Auth Platform, under **Settings**, **Advanced settings**.

For Apple you need a paid developer membership, a services ID with the redirect address, a team ID, a key ID and the key file. The lines `BURROW_CONNECT_GOOGLE_CLIENT_ID` and so on from the [separate server](own-connect-settings) work here too, in the container's settings. They come before what is in Settings.

A Google or Apple account opens nothing by itself, whatever its email address is. There are two ways to give someone theirs:

- **You have a username already:** sign in with your password, open **Settings**, **Signing in** and choose [**Add a Google account**](server-signin#several-accounts).
- **For a new user:** under **Settings**, **People**, choose **Add person** with **Invitation** and send them the link. It works once, for seven days. They have no password.

With two-factor sign-in on, you're asked for the code after Google too. {server} can't see whether Google asked for a second step. You can turn on **… is enough without the code** under **Signing in**, which takes a code once.

Adding a device still asks for your password when you came in with Google: a browser someone borrows is often signed in to Google as well. Without a password you enter the code from your authenticator app. Without that either, you sign in with Google again, and Google has to say that you did it a moment ago. It doesn't always say so. So turn on two-factor sign-in or set a password right after you took the invitation.

A [new password from an admin](burrow-users#when-a-password-is-lost-or-stolen) also unlinks Google and Apple. Removing an account signs you out in all other browsers. The last way to sign in can't be removed.

| Message | What to do |
|---|---|
| Google needs both the client ID and the client secret | Fill in both |
| Google doesn't accept that client ID with that secret. | Copy both again from the same client at Google |
| Apple needs the services ID, the team ID, the key ID and the key | Fill in all four |
| what was saved can't be read any more. Enter it again | The file `remotes.key` in the state folder is gone or another one. Enter the values again |
| This comes from the container's settings. Change it there. | A `BURROW_CONNECT_` line sets it |
| … has no other way to sign in than …. Set a password for them first. | Turning it off would lock that person out |
| This is your only way to sign in. Set a password first. | Set one in Settings, then remove the account |
| … can sign in already. If they lost their way in, set a new password. | Invitations are only for people who haven't used theirs |
| This way to sign in isn't set up on this server. | An admin has to set it up, as above |
| … only works at …. Open that address first. | You're at the home address. Google sends people back to the other one |
| That isn't linked. | It was unlinked in another window. Load the page again |
| Enter your password instead. | You have a password, so Google can't stand in for it |
| Two-factor sign-in is off. | There is no code to skip |

## If you ran a separate Connect server before

Accounts don't move over. Sign out on each device, stop the old server, lead its name to port 47824 with scheme `https` as above, and sign in again. Your files aren't touched. A device you forgot says that the server doesn't recognize it: sign out and in there. Keep the old server's data until everything works.

The [separate server](own-connect) is still the right one if you have no NAS, or want links that come straight from a computer.

## Give it another name

Change the line `BURROW_SERVE_CONNECT` to the new address, lead that name to port 47824 as above, and start the container again.

- **Computers and phones** need nothing. They go on at the old name, so keep it leading to the same port. If you give the old name up, first sign out on each device and sign in at the new address.
- **Browsers** open the new address and sign in once more.
- **Google:** add the new redirect address from **Settings**, **Signing in** to the client in the Google Cloud console.
- **AIs:** connect them again at the new address, and remove the old connector in the AI app.
- **Links** stay as they are.

It can also be the name your links have. Then that address shows the sign-in for your files to everyone who opens it without a link, so a name of its own is better.

## Go back

Take the line out and start the container again. Devices then can't sign in here any more, and everything else goes on. The accounts wait in the state folder until you add the line again.

Going back to an older version of {server} works too. If it doesn't know the line, it ignores it: computers and phones that were on your account show up there as paired phones. Remove the ones you don't want to have access. Nobody can sign in with Google or Apple there, so give people without a password one first. If a password changes there, link Google again afterwards.

## Back it up

The whole state folder is the full backup. `burrow backup x.db` also writes `x.connect.db` with the accounts and their device lists. The NAS's own keys are in `connect/users` in the state folder and only there.

After you put an older copy back, look through **Devices**: one you removed since then can be on the list again, until a device that knows better connects.

## What happens behind it

The Connect server runs inside {server}, on the same port. The name in the address decides: under the new one you get {app} and the sign-in for devices, under every other name what was there before.

Each username is one account. The NAS is the first device on it, and can let others in. That's why you can approve a new device in any browser and don't need a second one.

## Who you trust

Between two of your devices everything stays encrypted on the way, and each one checks the signed list of devices itself. But here **the server is one of your devices**, and that's a difference from a server someone else runs:

- Whoever controls the NAS, or gets its state folder, can add a device to any account and reach the folders people share from their computers.
- An admin has no button for that, but can set a new password for a person and sign in as them.
- A stolen password opens the NAS from the internet. So use two-factor sign-in.

The page that signs in a device says so: **This server is a NAS. Whoever runs it can reach the folders you share on this device.**

## Limits

- A link stays on the device that has the file. If that's a computer, it has to be on for the link to open.
- Google and Apple work only at the address of the Connect server, not at the home address.
- Two people can't share one account or see each other's devices. Give both [access to the same folders](server-app#people) on the NAS.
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
| Files at home are slow | In the apps, see that the addresses in step 3 are right. In a browser, see [The browser at home](#the-browser-at-home) |
| It goes round between two pages when you sign in | Open the address anew in a fresh tab. Check that the proxy passes the name on unchanged |
