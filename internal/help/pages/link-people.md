---
title: A link for certain people
about: Give the email addresses of the people who may open a link. They prove who they are with Google, Apple or a code by email.
for: server
words: share with email, only certain people, limit link, private link, restrict access, email address, google sign in for a link, apple sign in for a link, invite by email, send link by email, share with one person, who can open, allow list, code by email, not on the list
related: make-link, manage-links, open-link, server-signin
---

This is for links to what is on a {server} that is [the server for your devices](burrow-connect). It needs [Google or Apple sign-in](burrow-connect#google-and-apple-for-usernames) set up there. Where that is missing, the choice isn't shown.

## Choose who can open it

1. Make a link to [a file or folder](make-link), a shared folder, or one that [receives files](server-app).
2. Under **Who can open it**, choose **Only these people**.
3. Type an email address and press Enter. Several at once work too, with commas between them. A link can be for 50 people.

   ![The options of a link for certain people: two email addresses, a field for the next one, and the switch Email them the link](link-people)

4. If [email is set up](server-signin#email), **Email them the link** sends it to each of them. If you set a password, the email says that there is one, but not which.
5. Choose **Make link**.

A password, an end and a download limit work as always, on top of the list.

## Change the list

Choose the link under **Links**. What you change there is saved at once. Whoever you take off can't open anything any more, also when they have the page open: a download that is running still ends, the next one doesn't begin. If nobody is left on the list, nobody can open the link. **Anyone with the link** opens it for everyone again.

## What the other person sees

**This link is for certain people**, and the buttons **Continue with Google** and **Continue with Apple**. Nothing about the files or about you. They don't get a username on your server, and nothing else opens with it.

- If the address isn't on the list, the page says which one they came with. They can choose another account.
- With email set up, they can also type their address and choose **Email me a code**. That works for people with neither Google nor Apple, and for those whose Apple account hides its address. The code works for 10 minutes. The page says the same for every address, so nobody can find out who is on the list.

After 12 hours the page asks again. If that happens while files are being sent, choose **Sign in again**, and sending goes on.

## What happens behind it

Google or Apple tell {server} the address, and whether they checked it. Only a checked one counts. Capital letters don't matter, everything else does: `ann@gmail.com` and `a.nn@gmail.com` are two addresses here. The list is read again at each request.

Under **Visits** and **Activity** is who opened the link, by address. **Not on the list** is someone who proved another address. **Link emailed** and **Email not sent** say how the emails went.

An AI that may make links can name the people too.

## Limits

- It works for links on the server only, not for links to files on your other devices.
- The phone app shows such a link like any other, and can't change the list yet.
- A [receive code](server-app) works for whoever has it. A link that takes files only from certain people has no code, so the sending program can't use it, and files can't be sorted by sender.
- An older version of {server} doesn't know the list. It asks for a password that nobody has, so the link stays shut.

## If something goes wrong

| What you see | What to do |
|---|---|
| Add an email address first. | You chose **Only these people** and the list is empty |
| Check the email address. | The one in the field isn't complete |
| … isn't an email address. | The same |
| … isn't one of them. | The visitor's address isn't on the list. Add it, or they choose another account |
| That account has no confirmed email address. Use another one. | Google or Apple didn't check the address. A code by email works too |
| Signing in didn't work. Try again. | It took longer than ten minutes, or began in another browser |
| It can't be opened right now. Ask the person who sent it. | Google and Apple sign-in are off on the server, or its address has no `https` |
| Links on that device can't be for certain people. Choose Anyone with the link, or another device. | The folder is on another device or an older version |
| a link can be for … people at most | Make a second link |
| links for certain people need sign-in with Google or Apple on this server | An admin sets it up under **Settings**, **Signing in** |
| you emailed too many links today; make it without emailing it | 300 emails a day for each person. Send the link yourself |
| too many emails wait to be sent | Look at [Email](server-signin#email), and send the link yourself |
| a code for receiving files works for whoever has it; make an upload link for certain people instead | Make a new link and choose the people there |
| add the email address of someone who may open it | Said to scripts and AIs that sent an empty list |
| … isn't an email address | The same, for one that isn't complete |
| choose either anyone or a list of people | Said to scripts |
| say whom to email the link | The same |
| this link is for certain people | Files were being sent when the sender was taken off the list |
| sign in again | The 12 hours are over |
