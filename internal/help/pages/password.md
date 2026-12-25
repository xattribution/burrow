---
title: Sign in with a username and password
about: For {connect} servers that someone runs for you or that you run yourself. Make your login, sign in, change the password, and get in again when you forgot it.
for: computer, android, connect
words: username, user name, login, log in with password, password sign in, make a login, create login, invitation, invited, invite link, invitation key, change password, change my password, new password, wrong password, reset link, stop using google
related: own-logins, own-connect, account-page, trouble-signin
---

A [Connect server of your own](own-connect) can keep usernames and passwords itself, so nobody needs Google or Apple. The server {app} comes with, if it has one, only offers those two.

You can't sign up by yourself. The person who runs the server sends you an invitation. If that's you, [make the first login](own-logins#the-first-login) with the key from the log.

## Make your login

1. Open the link you got. It goes to a page called **Make your login** and fills in the key. If you only got a key, open the address of the server with `/setup` at the end and type it.
2. Choose a **Username**: 2 to 64 letters, digits or `. _ - @ +`, without spaces. It can look like an email address, but nothing is ever sent there.
3. Choose a **Password** with at least 10 characters. A few words together work well. **Show password** lets you check it.
4. Choose **Make login**.

   ![The page Make your login, with the key filled in, a username and a password](login-invite)

The page says **Your login is ready** and what comes next: signing in on your devices.

An invitation works once, for 24 hours. If it's too late, ask for another one.

## Sign in on a device

1. On the first screen of {app}, choose **Use my own server** and [type its address](own-connect#tell-your-devices-about-it), if it isn't there yet. Then choose **Sign in with a password**.
2. Your browser opens. Type your username and password and choose **Sign in**. Capital letters count in the password, not in the username.

   ![The page in the browser with the username, the password and Sign in](login-signin)

3. Check that the page names your device and your username, and choose **Sign in this device**. On your own NAS it says **Add this device**, and that is all.

From here it's the same as with Google or Apple. The first device starts your account, and every other one has to be [approved on a device you have](approve-device).

## Change your password

1. Open the address of the server with `/account` at the end and sign in.
2. Under **Password**, type your **Current password**.
3. Type the **New password**.
4. Choose **Change password**.

   ![The part of the account page where you change the password](login-change)

Other browsers are signed out. Your devices stay connected, because each has its own key. A device that was waiting to be approved has to sign in again.

## If you forgot it

Ask the person who runs the server for a link to set a new password. They [print one on the server](own-logins#set-a-new-password-for-someone). Nobody can look up the old one, and the server sends no email.

1. Open the link. It goes to a page called **Set a new password** and shows your username. If you only got a key, open the server's address with `/reset` at the end, type the key and choose **Continue**.
2. Type a **New password** with at least 10 characters.
3. Choose **Save password**.

   ![The page Set a new password with the username and a field for the new password](login-reset)

The link works once, for 24 hours. Until you've saved a new password, the old one still works. You need nothing on your devices: they stay signed in.

## Add a username to the account you have

If the server takes passwords as well, you can sign in to the same account both ways. Afterwards you can do without Google or Apple.

1. Open the account page and sign in with Google or Apple as usual. If it says **Sign in again to add one**, do that first.
2. Under **Username and password**, choose a username and a password.
3. Choose **Add username**.

   ![The part of the account page where you add a username and password](login-add)

Your devices, your links and the recovery code stay as they are. Don't use an invitation for this: it would make a second, empty account.

## What happens behind it

The password goes to the server over an encrypted connection. The server keeps a one-way hash of it (bcrypt), not the password.

**A stolen password doesn't open your files.** A new device still needs your approval, a join code or the recovery code. But someone who has it could see how many devices you have, delete the account from the server, or [start your device list over](lost-devices) if no computer or phone of yours was on for a day. So choose one that you use nowhere else.

## Limits

- The username can't be changed.
- One login is one account. People who share an account share its login.
- There's no second factor for the password. The approval on another device takes that part.
- If you delete the account, the login goes with it. To start again you need a new invitation.

## If something goes wrong

| What you see | What to do |
|---|---|
| That username or password isn't right. | Check both. The page doesn't say which one is wrong, so nobody can find out who has a login here |
| Too many tries. Wait a minute and try again. | After ten wrong tries from one place you get about two a minute |
| That key isn't right, was already used or has expired. | Keys work once and for 24 hours. A newer key for a new password ends the one before. Ask for another one |
| That username is taken. Choose another one. | As it says. Capital letters make no difference |
| A username has 2 to 64 letters, digits or . _ - @ + and no spaces. | Accented letters don't work in it |
| The password needs at least 10 characters. | Make it longer |
| That password is too long. 72 letters and digits fit, and fewer accented letters or emoji. | Make it shorter |
| The current password isn't right. Nothing was changed. | Type the one you sign in with now |
| The password was just changed somewhere else. Sign in again. | If that wasn't you, ask for a link to set a new one |
| This account already has a username. | Each account has one. Reload the page to see it |
| Sign in again to do this. | Adding a username works for ten minutes after you signed in |
| {app} shows no **Sign in with a password** | This server doesn't take passwords, or {app} is set to another server. Check the address on the first screen |
