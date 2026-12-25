---
title: Signing in and adding devices
about: What to do when signing in fails, a device isn't let in, or a code is refused. With every message.
for: computer, android
words: can't sign in, login failed, sign in error, code refused, not approved, clock wrong, device list, session expired, browser doesn't open, google sign in problem, wrong account, can't sign in with google
related: password, approve-device, join-code, recovery-code, trouble-server
---

## Signing in stops in the browser

{app} opens your browser and shows **Finish signing in in your browser** meanwhile.

- **No browser opened?** Choose **Open the page again**. If nothing happens, your system has no standard browser set.
- **You finished, and nothing happens in {app}?** Go back to its window. If it still waits after a minute, choose **Cancel** and start again.
- **You chose the wrong account?** Choose **Cancel**, sign out of Google or Apple in the browser, and start again. With a username and password, type the other one.
- **Forgot your password?** With Google or Apple, ask them. If the sign-in page has **Forgot password?**, [use that](server-signin#get-back-in-by-email). On another server with usernames and passwords, [ask the person who runs it](password#if-you-forgot-it).

If {app} says **Signing in** and "Trying again", it has no connection to the server. It goes on by itself.

### On a device without a browser

A server or NAS can show a code instead. It says **Sign in on another screen** with an address and a code.

1. Open that address, which ends in `/device`, on a phone or computer.
2. Type the code. **Copy code** helps if both are the same computer.
3. Sign in and agree.

Only type a code you see on your own device. If someone sent you a code, close the page.

| What you see | What to do |
|---|---|
| **Signing in didn't work** | The sentence under it says why. Choose the button again |
| Signing in was canceled. | You or the page stopped it. Start again if you want to |
| Signing in was canceled. You can close this page. | The same |
| signing in was canceled | The same |
| Signing in didn't work. Start again, and if it keeps failing, tell the person who runs this server. | Google or Apple refused the server. The person who runs it finds the reason in its log |
| This sign-in link isn't complete. Start again from the app. | Don't open a saved or copied sign-in page. Start in the app |
| That sign-in has expired or was already used. Start again. | A sign-in works once and for a few minutes |
| The code has expired. Get a new one. | Start again on the device that showed the code |
| This page is out of date. Go back, reload it and try again. | It was open for too long |
| That form came from another website. | Start in the app, not through a link |
| Too many requests. Wait a moment and try again. | Wait a minute |
| The server is busy. Try again in a minute. | Wait a minute |
| Something went wrong on the server. Try again in a minute. | If it goes on, tell the person who runs it |
| There is nothing here. | The address is wrong |
| This isn't the kind of device that was approved. | Start again, and approve only the sign-in you started |
| That isn't a web address | {app} only opens web pages. Nothing to do |

Messages about usernames, passwords and keys are on [the page for those](password#if-something-goes-wrong).

## The new device isn't let in

[Approve a new device](approve-device) has the steps. These are the messages.

| What you see | What to do |
|---|---|
| This account has no devices yet, so there is nobody to approve this one. | Start again. The first device needs no approval |
| None of the devices on this account can approve another one. Use the recovery code, or start over. | Only a NAS is left. See [when you've lost all devices](lost-devices) |
| Another device is already approving this one. | Go on there |
| this device approved it already | Look at the new device. If it still waits, start again there |
| That request to join has expired or was withdrawn. | Sign in on the new device again |
| that request can't be used; start again on the new device | The same |
| the new device's answer doesn't match its request, so it wasn't approved | Start again on the new device. If it happens twice, don't go on: something between the two isn't right |
| there is nothing to answer right now | You answered already, or it took too long |
| there is nothing to check right now | The same |
| This device is already on the account. | It's in. Close the window and open {app} from its icon |
| check the devices on your account first | After a recovery, [answer the question](lost-devices) about your devices before anything else |

## Codes

| What you see | What to do |
|---|---|
| That join code was already used, has expired or belongs to another server. | Make a new one. They work once and for an hour |
| this device is already on an account | The code is for another device |
| this device is on your account's list already | It joined before. Remove its old entry on another device, then use a new code |
| This device is still on another account. Sign it out there first. | Sign out, then use the code |
| could not draw the QR code | Choose **Copy join code** instead |

More are on [join codes](join-code#if-something-goes-wrong) and [the recovery code](recovery-code#if-something-goes-wrong).

## The clock

The signatures of your devices carry the time. A clock that's wrong by more than a few minutes makes them useless. Turn on automatic time in the system's settings.

| What you see | What to do |
|---|---|
| This device's clock is wrong. Set the time and try again. | Set the time, and the time zone too |
| request signature missing or wrong: this device's clock is off | The same |
| the two devices' clocks are more than five minutes apart; set the time on both | Look at both devices |

## This device isn't on the account any more

| What you see | What to do |
|---|---|
| This device was removed from the account. | Another of your devices took it off. Sign in again if you want it back |
| This device was removed from the account. It has to join again as a new device. | The same |
| This device isn't signed in. | Sign in again |
| This device isn't signed in to that account. | You changed accounts. Start again |
| This device isn't on the account's device list yet. | It has to be approved first |
| this device isn't on the account | The same, or it was removed |
| this device isn't on an account | Sign in first |
| sign in first | The same |
| That device hasn't signed in to this account. | The new device used another account. Sign in there the same way as on your other devices |
| There is no such device on this account. | It was removed in the meantime |

## The device list

Your devices keep [a signed list](security#the-device-list) of who belongs to your account. These messages mean that two versions of it don't fit together. Usually an old backup was restored or the account was started over. It could also be someone trying to slip something in, so {app} stops instead of guessing.

A message at the top says **Something is wrong with your device list.** and then what:

| What it says | What to do |
|---|---|
| Studio PC has a different device list than this one, so the two no longer connect | Look at **Devices** on both. Remove what you don't know. If they still differ, sign out on the one with the wrong list and sign in again |
| This account was started over on another device, so this device no longer belongs to it. | Sign out here, then sign in again |
| {connect} no longer recognizes this device | If you deleted the account or started it over, sign out here and sign in again |
| {connect} sent a device list that doesn't check out. | This device keeps using the last good one. If it stays, tell the person who runs the server |

Other messages about the list:

| What you see | What to do |
|---|---|
| the device list doesn't check out | As above |
| the server sent a different or older device list than this device has seen | As above. If you run the server and restored a backup, restore the newest one |
| Another device changed the device list first. | Try again. It's read anew |
| The change to the device list was refused: … | The reason follows. Try again |
| The new device list was refused: … | The same |
| This account's device list has grown too long. Start over with a new one. | It takes thousands of changes. [Start over](lost-devices#you-lost-all-of-them-and-have-no-code) |
| This device isn't allowed to manage devices. | A NAS can't. Use a computer or phone |
| that isn't a valid device key | The code or the request is damaged. Start again |

## {app}'s own window

| What you see | What to do |
|---|---|
| **Open {app} from its icon** | This window isn't signed in to {app} on this computer. Close it and open {app} from its icon |
| Open {app} from its icon to sign in here. | The same |
| {app} couldn't open its settings. | Quit {app} and open it again. If it goes on, restart the computer |
| account.json is damaged: … | The file with this device's sign-in can't be read. Restore it from a backup, or delete it and sign in again. No files are lost |
| device.key is damaged: … | The same for its key. The device then joins as a new one, and you remove the old one |
| could not save this device's key: … | The disk may be full, or {app} may not write in its own folder |
| %LocalAppData% isn't set | Windows didn't say where programs keep their data. Sign out of Windows and in again |
