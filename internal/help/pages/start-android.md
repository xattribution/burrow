---
title: Get started on an Android phone
about: Install {app} on your phone, sign in, let it in from another device, and open your computers' folders.
for: android
words: install on phone, mobile app, android app, phone setup, apk, sign in on phone, first time phone
related: approve-device, password, phone-files, phone-share, phone-sync
---

If you have a computer, [set that up first](start-computer). The phone opens the folders your computers and NAS share, so it needs one of them.

## Set it up

1. Install {app} from the website of the server you use and open it.
2. Tap **Continue with Google** or **Continue with Apple**, the same one as on your computer. With your own server, tap **Use my own server** first and type its address. Then the button may be **Sign in with a password**.

   ![The first screen on the phone, with the buttons for Google and Apple, and Scan a code](phone-welcome)

3. Sign in in the browser that opens and agree there. The phone says **Finish signing in in your browser** and goes on by itself after that.
4. The phone asks to be let in from another device. Open {app} on your computer, choose **Review**, and type the six digits the phone shows. [Approve a new device](approve-device) has all of it with pictures.
5. When the computer says **Approved** with the same digits, tap **Yes, the same digits**.

   ![The phone asks whether the other device says Approved with these same digits](phone-confirm)

You see **All devices** with every computer and NAS that shares folders. Tap one to [open its files](phone-files).

## Other ways in

- **Scan a code**, or **Scan a code instead** once you're signed in, is the quickest if your computer shows a QR code under **Add device**. It needs no digits.
- **Use a join code or recovery code** is for typing or pasting a code. If you typed a recovery code first, sign in after it: it's used right then.
- **Use my own server** is for [a Connect server](own-connect) that you or someone you know runs. The window says: For a Connect server that you or someone you know runs. Your devices sign in there. Type the **Server address**. After that the first screen says **Signing in to** with its name.
- **Scan a code** also connects to one server directly, [without an account](phone-app#sign-in), with the code from its Settings.

![The window on the phone where you type the address of your own server](phone-own)

## If you have none of your devices

Tap **I don't have any of my devices**. It asks **Start over with this phone?** If you have your recovery code, use that instead. Starting over signs out every other device on this account. Their files stay where they are, and you can sign each one in again. Then tap **Start over**. [When you've lost a device](lost-devices) explains both ways.

If only a NAS is left, the phone offers **Use my recovery code** and **I don't have the code**.

## Good first steps

- [Back up your photos](phone-sync) to a computer or NAS.
- [Send a file](phone-share) to someone from any app, with a QR code.
- Make a [recovery code](recovery-code) if you haven't.

## Limits

- {app} needs Android 10 or later.
- Your other devices can't open the phone's own files. Copy them over, or use sync.
- The phone and at least one other device have to be connected to the internet or the same Wi-Fi.

## If something goes wrong

| What you see | What to do |
|---|---|
| This server has no way to sign in yet. Set one up on the server first. | Whoever runs that server has to turn on [usernames and passwords](own-logins), or add Google or Apple |
| **This phone wasn't let in** | The sentence under it says why. Tap **Try again** and type the new digits |
| Before you try again, look at Devices on your other device. If this phone is listed there, remove it. | Do that first, then sign in again |
| Scanning needs the camera. You can type the code instead. | Allow the camera in Android's settings, or type the code |
| This phone has no browser to sign in with. | Install any browser, then try again |
| **This phone was taken off the account** | Another of your devices removed it. Files saved on the phone are still there. Sign in again if you want it back |
