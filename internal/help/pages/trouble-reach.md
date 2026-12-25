---
title: A device can't be reached
about: What to check when a device is offline, out of reach, or slow, and what each message means.
for: computer, android
words: offline, not connected, sleeping, wake, slow transfer, relay slow, firewall, timeout, connection lost, device not found, network problem, vpn, doesn't show up, not showing up, laptop missing, computer not showing, can't find my computer, computer asleep, wake on lan, can't connect, server down, too slow, blocked at work, antivirus, can't open files, app won't start, app won't open, app crashes, says offline
related: devices, trouble-signin, plan, add-nas
---

![A folder on a laptop that's offline, with what still works](reach-away)

## The device says it's offline

Go through this in order.

1. **Is it on and awake?** A sleeping computer can't be reached. Wake it, and change its energy settings so it doesn't sleep while others need it.
2. **Does {app} run there?** Look for its icon next to the clock, or in the menu bar on a Mac. In **Settings** there, turn on **Start with the computer**.
3. **Does it have internet?** Open any website on it.
4. **Is it still on your account?** If it says that it was removed, [approve it again](approve-device).
5. **Is it a NAS?** Look at `docker logs burrow`.

{app} notices by itself when the device is back. **Try again** asks at once.

While it's off, folders you opened before can still be looked at. Your other devices work as usual.

## It's on, but out of reach from here

The words are "On, but out of reach from here", and in the folder "can't be reached from here". The device talks to the server, but nothing gets through from yours.

- If both are at home: is one of them in a guest Wi-Fi? Such networks keep devices apart. A VPN can do the same.
- If you're away: has [your plan](plan) ended, or can't the server be reached? Then devices only find each other at home.
- Wait a minute and try again. After a computer changes its network it takes a moment.

## It's slow

Look under [Devices](devices) at the connection.

- **Through {connect}** and **Cloudflare** are slower than the others. If both are at home, put them in the same network. For a NAS, [give it its home address](add-nas#make-it-faster-at-home). A VPN such as Tailscale on both devices is a direct way when you're out.
- Away from home, the upload speed of the place where the file is sets the pace. Many home connections send much slower than they receive.
- If it says **Used up** in Settings, this month's [data limit](plan#what-counts-toward-the-limit) is reached.

## {app} itself doesn't answer

| What you see | What to do |
|---|---|
| **{app} stopped.** | It isn't running on this device any more. Open it from its icon. The page carries on when it is |
| **{app} isn't running** | The same |
| {app} didn't answer | It's busy or stuck. Quit it from its icon next to the clock and open it again |
| {app} is already starting or stopping; try again in a moment | Wait a few seconds |
| the {app} window didn't answer | Close the window and open it from its icon |
| part of {app} is missing. Install it again. | A file was removed, perhaps by a virus scanner. Install it again. Your settings stay |
| quit {app} first | Choose **Quit** from its icon, then try again |

## The server can't be reached

| What you see | What to do |
|---|---|
| **{connect} can't be reached.** | Devices on the same network still work. Check this device's internet connection. If it's fine, the server may be down: wait |
| No connection to {app}. Devices on this network still work. | The same, on a phone |

A company or school network can block it. It needs HTTPS on port 443 to the server's address, and connections that stay open.

## Every message

| What you see | What it means and what to do |
|---|---|
| that device is asleep, off or not connected | Go through the list at the top |
| That device is offline. | The same |
| the device is offline | The same, on the drive |
| the device didn't answer in time | It's busy, or the connection is very slow. Try again |
| the server gets too many requests right now | Nothing to do. It goes on by itself in a few seconds |
| That device is busy. Try again in a moment. | Too many requests at once, for example many large copies. Wait a little |
| The connection to that device broke. | It went to sleep or changed its network. Try again |
| that device answered with error 500 | Something went wrong on that device. Restart {app} there |
| the device answered with error 500 | The same, on the drive |
| what answered isn't that device, so nothing was sent | Another machine has its old address now. It sorts itself out within a minute |
| that device isn't on this account | It was removed, or it's on another account |
| that device has a different device list; one of the two was shown a false one | See [the device list](trouble-signin#the-device-list) |
| the two devices' clocks are more than five minutes apart; set the time on both | Turn on automatic time on both devices |
| too many attempts; wait a few minutes | Wait, then try again |
| Attic NAS can't be reached right now | Go through the list at the top |
