---
title: Add devices in the browser
about: On your own NAS you let a new computer or phone in from any browser. Sign in on it and choose Add this device, or use a code. Also how to remove a device.
for: server, computer, android
words: add device, approve in browser, approve in a browser, six digits, join code, qr code, wants to join, let it in, new phone, new laptop, remove device, lost phone, stolen laptop, revoke, password again, enter your password, downloads, get the app, rename nas
related: server-app, burrow-connect, approve-device, join-code, remove-device, start-android
---

This is for a {server} that is [the server for your devices](burrow-connect). There are two ways to add one. For both, the new device needs {app} first.

## Sign in on the new device

1. In the browser, open **Devices** and choose **Add device**. Get {app} for the new device there and install it. If none is listed, ask the person who runs the server where to get it.
2. On the new device, choose **Use my own server**, type the address shown and choose **Sign in with a password**.

   ![Add a device: the address to type on the new device, with Copy address](web-add)

3. The browser opens on it. Type your username and password, then the code if you use the second step, and choose **Sign in**. With Google or Apple, choose your account.

   ![The sign-in page of the server with a username and a password](web-signin)

4. Check that the page names your username, and choose **Add this device**. If it's someone else's, choose **Use another username**.

   ![The question Add this device, with the kind of device and the username](web-consent)

It's on your account right away, with your folders. On a computer, [choose what it shares](share-folder) next.

This needs {app} 0.1.2 or later. An earlier one says **Approve this device** and waits, and you let it in as below. So does a device whose browser is another one, with **Sign in on another screen**.

If a device shows up under **Devices** that isn't yours, choose it and [remove it](remove-device), then change your password: someone signed in as you.

## Let an earlier version in from the browser

Do this in any browser where you're signed in: on another device, or on the new one itself if it's a computer. {app} on a new phone has to stay on the screen meanwhile.

1. A line on top says that a new device wants to join. Choose **Review**.

   ![A line on top of the files: A new Windows PC wants to join, with the button Review](web-ask)

2. Now six digits appear on the new device, under **Type these digits where you approve this device**. Type them.
3. Choose **Approve**.

   ![Beside the files: the six digits and the button Approve](web-digits)

4. The page says **Approved** and shows the digits once more. The new device asks if they're the same. Choose **Yes** there.

   ![Approved, with the same six digits](web-approved)

It's there right away, with your folders. On a computer, [choose what it shares](share-folder) next.

> **Didn't you ask for this?** Choose **Don't allow**. Someone knows your password, so change it, turn on [the second step](server-app#your-sign-in), and look through **Devices**.

A computer or phone that's already on your account can [approve it too](approve-device).

## Use a code instead

Then nobody has to type a password on the new device.

1. Open **Devices** and choose **Add device**.
2. Choose **Show QR code**.
3. Scan the QR code with the phone, or choose **Copy join code** and [paste it in {app}](join-code) on a computer.

   ![Add a device with a QR code, the same code as text, and Copy join code](web-code)

The code works once, for an hour. Whoever has it gets into your account, so show it to nobody else.

## See your devices

**Devices** lists each one with how it's connected:

| Words | What they mean |
|---|---|
| **Home network** | Files go straight across your own network |
| **Tailscale** or **VPN** | Files go straight between the two through a VPN both are in |
| **Direct** | The device is away, and files go straight between it and the other one |
| **Through** and the name of your server | There was no direct way, so files go through your server |
| **Cloudflare** | The same, and the server is behind Cloudflare |
| **On** | The way there isn't known yet |
| **Offline since …** | It's off, asleep or without internet |

## Remove a device

1. Choose it under **Devices**.
2. Choose **Remove from account**, and once more when it asks.

   ![The list of devices with Studio PC chosen, and Remove from account beside it](web-devices)

It's signed out and can't open your files any more, and you can't open its files. Nothing on it is deleted, including what it copied before.

**Lost a device?** Remove it here. If someone may have your password as well, have an admin [set a new one](server-app#people). That signs out everything at once.

The NAS itself can't be removed. An admin can **Rename** it here, for all accounts.

## Why it asks once more

Adding a device lasts longer than your sign-in. If you signed in more than ten minutes ago, the page says what will happen and waits for **OK**. The same goes for pairing a phone, making a key for an AI, connecting Tailscale and letting AI keys in from outside. Approving a device with its six digits is such a question already.

What could lock someone out, such as changing people or how you sign in, asks for more. You choose [what that is](server-signin#confirming-changes).

## If something goes wrong

| Message | What to do |
|---|---|
| Those digits don't match | Read them again on the new device. After three wrong tries it has to ask anew |
| The new device didn't answer | Open {app} there, so that it's on the screen, and choose **Review** again |
| Approve this device on your NAS. | Starting over doesn't work on this server, and isn't needed. Open its address in a browser and approve the device there |
| This NAS runs the account, so it stays on it. | The NAS can't be taken off |
| Your account runs on it. | {app} on the phone says this about the NAS. You can't remove it there either |
| Only an admin can rename this NAS. | Ask one |
| the name comes from BURROW_NAME in the container's settings; change it there | As it says |
| this has to be done on a page of this server | Something else than the server's own page tried it. Do it on that page, opened at the address in your browser's bar |
| Too many attempts. Wait 15 minutes. | There were too many wrong passwords |
| No downloads show under **Add device** | The person who runs the server can list them with [BURROW_CONNECT_DOWNLOADS_FILE](own-connect-settings) |
