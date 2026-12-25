---
title: Get started on a computer
about: Install {app}, sign in, choose the folders you want on your other devices, and save the code that gets you back in.
for: computer
words: install, system requirements, which windows version, windows 7, setup, set up, first time, new user, download the app, sign in with google, sign in with apple, forgot password, forgot my password, reset password, lost password, windows, mac, linux, installation, macbook, sign up, create account, register, windows protected your pc, smartscreen, unknown developer, unidentified developer
related: approve-device, password, share-folder, drive
---

It takes about five minutes. Your files stay where they are, and nothing is shared until you choose it.

## What you need

- **Windows** 10 or later
- **Mac**: macOS 26 or later
- **Linux**: Debian, Ubuntu or another system that installs `.deb` packages. It says so if a part is missing
- A Google or Apple account. If you or someone you know runs a server, you need [its address](own-connect#tell-your-devices-about-it) and what it asks for, often [a username and password](password)

## Set it up

1. Download {app} for your computer from the website of the server you use, install it and open it. On Windows that's a setup program, on a Mac a disk image, on Linux a `.deb` package.

2. The first screen says **Your devices' files, on all your devices**. Choose **Continue with Google** or **Continue with Apple**. If you used {app} before, choose the same one again. With your own server, choose **Use my own server** first. Then the button may be **Sign in with a password**.

   ![The first screen of the app, with a button for Google and one for Apple](first-signin)

3. Your browser opens. Sign in there, check that the page names your device and your account, and choose **Sign in this device**. On your own NAS it says **Add this device**. Then go back to {app}.

   ![The page in the browser that names the device and the account before you agree](first-browser)

4. Under **Choose folders for your other devices**, choose **Add** next to each folder you want to open on your other devices. For one that isn't suggested, choose **Choose a folder**. On a Mac, turn on each folder you want and choose **Share**.

   ![The step where you choose folders, with suggestions such as Pictures and Downloads](first-folders)

5. Choose **Continue**. It's there once you've added a folder. Until then the button is **Not now**: you can add folders later, under **Settings**.

6. Add your phone or another computer with **Show QR code**, or choose **Later**. [Approving a new device](approve-device) explains what happens then.

7. Write down your recovery code or keep it in a password manager, then choose **I saved it**.

   ![The recovery code, with buttons to copy it, print it and say that you saved it](first-code)

If this isn't your first device, step 3 is followed by six digits, unless [your server is your NAS](burrow-devices). [Approve a new device](approve-device) has the steps, and you won't be asked for a recovery code, because your account already has one.

## What the recovery code is for

It's the way back into your account if you lose every device. Nobody else has it, so nobody can send it to you again. It isn't needed to sign in on a normal day.

## If you forgot your password

If you sign in with Google or Apple, {app} has no password of its own. Open their sign-in page and choose what they offer for a forgotten password.

If you sign in with a username and password, the person who runs the server can [give you a link for a new one](password#if-you-forgot-it).

Either way, your devices stay on your account meanwhile, and keep working.

## What happens behind it

- Google or Apple tells the server your email address, and nothing else is asked for. With a username and password the server learns [only those](password#what-happens-behind-it).
- Your computer makes its own key and starts a list of devices that only your devices can sign. The server keeps that list, but it can't add to it.
- The folders you chose are read where they are. {app} doesn't move them, and doesn't upload them.

## Good to know

- **It isn't a backup.** A file is only on the device it's on. Keep a second copy of what matters.
- **The computer has to be on** for others to open its files. In **Settings**, turn on **Start with the computer**, or on a Mac **Open at Login**, so you don't have to open {app} each time.
- Closing the window doesn't stop {app}. To stop it, choose **Quit** from its icon next to the clock, or in the menu bar on a Mac.

## If something goes wrong

| What you see | What to do |
|---|---|
| **Windows protected your PC** | Released copies are signed, but Windows can still warn while the app is new and few people have it. If you downloaded it from the website of the server you use, choose **More info**, look at the publisher, and choose **Run anyway**. If the publisher is unknown, it isn't a released copy, so only go on if you know who made it |
| macOS says it can't check the app, or that it's damaged | Released copies are signed, and Apple has checked them (notarized), so this shouldn't appear. Delete the app and download it again. A copy that someone built without signing it does this too |
| **Signing in didn't work** | Choose the button again. If the browser didn't open, choose **Open the page again** |
| This sign-in has expired. Start again from the app. | The page was open for too long. Go back to {app}, choose **Cancel**, and sign in again |
| Can't reach {connect}; check the internet connection | Check that this computer is online. A firewall has to allow HTTPS, port 443 |
| The new screen asks for six digits | The account already has a device. Follow [Approve a new device](approve-device) |
