---
title: Make a link with a QR code
about: Give anyone a file or a folder. They open it in a browser, without an account and without the app.
for: computer
words: share link, qr code, send a file, share with someone, public link, password on a link, expiry date, download limit, guest, stop sharing a link, share with friends, stop someone from downloading, share a movie, share a video, send by mail, whatsapp
related: link-people, share-folder, approve-device
---

## Make the link

1. In **Files**, choose the three dots next to the file or folder. A right click works too.
2. Choose **Share link**.

   ![The menu of a file, with Share link among its actions](link-menu)

3. Change what you need: when the link **Ends after**, a **Password**, and a **Download limit**. If you change nothing, it ends after 7 days.
4. Choose **Make link**.

   ![The options of a link: when it ends, a password, a download limit](link-options)

5. Choose **Copy link** and paste it into a message.
6. Or let the other person point their phone's camera at the QR code.

   ![The finished link with its QR code, its address and the button Copy link](link-made)

On a server with Google or Apple sign-in you can also choose [who can open it](link-people), by email address.

If you set a password, send it another way than the link. Whoever has both can open it.

## Change it or turn it off

Every link is under **Links**, also the ones on your other devices. Choose one to change when it ends, its password or its download limit. What you change is saved at once, and the address stays the same.

**Turn off** stops a link right away. To use it once more, find it further down under **Links** and choose **Turn on again**. Files that someone already downloaded stay with them.

## With a server of your own

If your account is on [a server you run yourself](burrow-connect), every link has the server's address, also one to a file on a computer. The other person talks to the server, and the server gets the file from the computer while they read it.

**Keep a copy on** the server makes the link work while the computer is off too. The copy is made right away, and you can turn this on or off later under **Links**. If the server has the same file already, from a backup for example, it uses that one. When you add or change files in the folder, the copy follows at the next visit. The copy is deleted with the link.

When the computer is off and there is no copy, **Links** says that the link **Waits for** it. It opens again by itself when the computer is back.

## What the other person sees

A page with the file, or with the folder and everything in it. They can look at pictures and documents there and download them, one by one or a whole folder as a zip. They can't change or add anything, and they don't see your other files.

## What happens behind it

The link leads to the device that has the file, and the file comes straight from there. {connect} passes the connection on without opening it and keeps no copy. On a server of your own the file passes through the server, which can read it and stores it only if you ask for a copy.

There is one difference from the way your own devices talk. A browser checks who it is talking to by the web address, and that address belongs to whoever runs the server. In theory they could stand in for your device, and that would leave a public record. For something very private, add the person's device to your account, or don't use a link.

## Limits

- **The device with the file has to be on.** Until it's back, the page says that it's asleep or offline. With a copy on your server it can be off.
- A link to a folder shows what is in the folder now, not what was in it when you made the link.
- **Download limit** counts downloads, not visits. A whole folder as a zip counts as one.
- You can only make a link to something in a [shared folder](share-folder).

## If something goes wrong

| What you see | What to do |
|---|---|
| This link only opens on your own network. | Your server isn't set up for links from outside. The link works for people in your home |
| This link only opens on Studio PC itself. It has no address other people can reach right now. | The device isn't connected to {connect}. Check its internet connection, then open the link's page again |
| Atlas didn't answer. Links are made there. | Your server is off, or you have no connection to it. Try again when it's back |
| that device has an older version. Update it first | Update {app} on the computer that has the file |
| it isn't in a folder that device shares, or can't be shared by you | [Share the folder](share-folder) on that computer first |
| links to other devices need a server of your own | Only a server you run yourself can do that. Make the link on the computer itself |
| **Download limit reached** | Choose the link under **Links** and allow more downloads, or make a new link |
