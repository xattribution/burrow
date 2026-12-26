---
title: Ways to sign in to your server
about: Several Google and Apple accounts for one person, an authenticator app for everyone, no more passwords, and an email address that gets you back in.
for: server
words: second google account, link google, link apple, add google account, remove google, two accounts, mandatory second step, everyone needs it, turn off password, passwordless, only google, disable passwords, recovery email, reset by email, lost password, smtp, mail server, email settings, gmail app password, starttls, send a test, session age claims, pin, confirm changes, asks for password again, stop asking for password, ok only
related: server-app, burrow-connect, burrow-users, trouble-signin
---

All of this is for a {server} that is [the server for your devices](burrow-connect), under **Settings**. If you change nothing, everyone signs in as before.

## Several accounts

Under **Settings**, **Signing in**, the part **Google and Apple** lists every account that opens your username here.

1. Choose **Add a Google account** or **Add an Apple account**. Google asks which one.

   ![Settings, Signing in: the password, the choice of ways to sign in, the recovery email, and two linked accounts](signin-ways)

2. Sign in there. You come back to this page, and the account is in the list.

You can have as many as you like, up to 20, also several from Google. Each belongs to one username only. **Remove** takes one off and signs you out in all other browsers. The last way to sign in can't be removed.

If you use an authenticator app, each account has a switch **… is enough without the code**. Turning it on takes a code once.

## Without a password

**Sign in with** has two choices. With **Password too**, both work. With **Only Google and Apple**, your password is deleted, and nobody can sign in with it any more.

1. Add your Google or Apple account first.
2. Choose **Only Google and Apple**. You go to the provider once, which proves that this way works.

**Without a password you can only sign in at** the address with `https` and a name: Google can't send anyone back to the address at home. To go back, choose **Password too** and type a new one.

**Locked out?** With a recovery email, choose **Forgot password?**. Otherwise [set a password in the container](burrow-users#when-a-password-is-lost-or-stolen). That turns passwords on again.

## Confirming changes

Some changes could lock you out or hand everything over: how you and others sign in, people and their folders, the recovery email, the mail server, and opening the app under every address. If you signed in more than ten minutes ago, {server} asks you to confirm them. Under **Signing in**, **Confirming changes to sign-in, people and email**, **Confirm with** says how:

| Choice | What it asks for |
|---|---|
| **Google** or **Apple** | One click. Their page opens in a window of its own, and what you typed stays |
| **Password** | Your password here |
| **Authenticator app** | The code it shows |
| **PIN** | 4 to 8 digits you choose. It answers **PIN saved** |
| **OK only** | Nothing but **OK**. Anyone at a browser where you are signed in can then lock you out |

Until you choose, it is Google or Apple if you added an account, and otherwise your password. Changing it asks in the present way once. After you confirmed something, the next ten minutes don't ask again, except with **OK only**, which asks each time.

What you sign in with always counts too, under **Use your password** or **Use Google**. So a forgotten PIN locks nobody out. After five wrong ones the PIN rests until you confirm another way. It never signs anyone in. **Change** beside **PIN** makes a new one.

## Recovery email

Offered once an admin [set up email](#email).

1. Under **Signing in**, choose **Add** beside **Recovery email**.
2. Type the address and choose **Send code**.
3. Type the code from the email within 10 minutes and choose **Save**. It answers **Recovery email saved**.

Changing or removing it has to be [confirmed](#confirming-changes), and the old address is told.

### Get back in by email

1. On the sign-in page, choose **Forgot password?**.
2. Type your username and choose **Send link**. The page says the same for every username, so nobody can find out who has one here. **Back to sign in** leads back.
3. Open the link in the email. It works once, for 30 minutes.
4. Type a new password, and the code from your authenticator app if you use one. Other browsers are signed out.

If your password is off, the link signs you in once, so that you can add another account.

## For everyone on this server

Admins see this part under **Signing in**.

- **Authenticator app:** **Optional** or **Required**. If it's required, whoever has none sees **Set up an authenticator app** at their next sign-in, and nothing else opens before that. People who are signed in have to sign in again. Nobody can turn it off. Whoever comes by Google or Apple may have to type their password there too. **Use another username** leaves that page. Turn on your own first.
- **Google and Apple sign-ins count:** with it on, someone who comes in with Google or Apple needs no authenticator app. A person who uses one is still asked for the code, unless they chose otherwise.
- **Others confirm with:** what people who aren't admins need at least for [confirming changes](#confirming-changes). **What they choose** leaves it to them, **A PIN or stronger** rules out OK only, and **How they sign in** rules out a PIN as well. Nobody is asked for less than they chose.
- **Everyone signs in with:** **Only Google and Apple** deletes every password. It's possible once everyone who has a password has also linked an account. New people then get an invitation. If someone lost their account, open them under **People** and choose **New invitation** beside **Lost their account**. It asks **New invitation for …?** first, because it ends their sessions and takes their devices off.
- **Google sign-in** and **Apple sign-in** hold [the keys from Google and Apple](burrow-connect#google-and-apple-for-usernames).

Tokens and devices that are on an account already go on as before. They don't sign in with a password.

## Email

{server} sends no email until you name a mail server. Most mail providers have one. Some want an app password made for it.

1. Open **Settings**, **Email**.
2. Fill in the **Mail server**, its **Port**, the **Username** and **Password** for it, and under **Mails come from** the address people see.
3. Choose **Save**. {server} signs in to the mail server first, and only keeps what works. It answers **Email is on**.
4. Choose **Send a test**. It answers **Sent to …**.

   ![Settings, Email: the mail server, how it is encrypted, the username and the address mails come from](signin-email)

Choose **TLS** (port 465) or **STARTTLS** (port 587). **None, at home only** is for a mail server on your own network. The password is stored encrypted and never shown again. To stop, choose **Turn off**: recovery emails stay saved, but no link can be sent.

## What happens behind it

Links and codes are stored as a hash. A code works five times at most, and requests are limited for each username and each address. A new password from an admin ends the linked accounts and the recovery email of that person.

An older version of {server} opens the same database. It knows the accounts, but not the recovery email or what everyone has to do. A password that was deleted stays deleted there.

## Limits

- Google and Apple can't be reached from the address at home.
- If the server runs without the line `BURROW_SERVE_CONNECT`, nothing on this page is there, and an authenticator app isn't required.

## If something goes wrong

| Message | What to do |
|---|---|
| A PIN has 4 to 8 digits. | Digits only, no letters |
| That PIN was wrong too often. | Confirm another way. Then the PIN counts again |
| Confirm this another way. | You were asked for something other than that account. Close the question and try again |
| You can't choose that here. | An admin wants more than that, or you have no such app or account yet |
| … has no Google or Apple account linked that works here. | That person adds one under **Signing in**, then try again |
| Add your Google or Apple account first. | As it says, further down on the page |
| Add your … account first. | The same |
| Open … to change this. | You're at the address at home. Open the other one |
| This is your only way to sign in. Add another account first. | Add another one, then remove this one |
| With another team ID … couldn't sign in any more. Set a password for them first. | Apple names people anew for each team. With a password they can add their account again |
| Add another account for yourself under Signing in. | An invitation is for others |
| Passwords are off on this server. | Sign in with Google or Apple |
| Passwords are off on this server. Make a new invitation for them. | Under **People**, choose **New invitation** |
| Set up your own authenticator app first. | Do that, then require it from everyone |
| You need the code to confirm changes here. … | You have no password, and Google doesn't say when you signed in. Set a password, then turn the app off |
| Everyone on this server needs an authenticator app. | An admin decided it, so it can't be turned off |
| This server asks for the code after Google and Apple too. | **Google and Apple sign-ins count** is off |
| This server now asks for an authenticator app. Sign in to set it up. | Sign in as always. The next page shows the picture to scan |
| This link was used already or has expired. Ask for a new one. | Choose **Forgot password?** again |
| That code is wrong or too old. | Use the newest email. After five wrong tries you need a new code |
| that isn't an email address | Check it. Only one address, without a name |
| This server can't send mail yet. An admin sets it up in Settings. | See [Email](#email) |
| This server can't send mail. | The same |
| Set up email first. | The same |
| Too many attempts. Wait an hour. | As it says |
| Too many codes were sent. Wait an hour. | As it says |
| Type the mail server's name and its port, such as smtp.example.com and 465. | One of the two is missing |
| Type the password for the mail server. | It isn't kept when the server or the username changes |
| Type the address mails come from, such as nas@example.com. | As it says |
| the address mails come from isn't one | The same |
| Choose how the connection is encrypted. | Said to scripts |
| The username or password has a sign in it that can't be sent. | Usually a line break from copying |
| the mail server said: … | Its own words. 535 means a wrong username or password |
| the mail server didn't answer | Check name and port. Some internet providers block port 25 |
| there is no mail server with that name | Check the spelling |
| the mail server's certificate isn't valid for that name | Use the name the provider gives, not an address |
| the mail server doesn't speak TLS on this port | Try **STARTTLS**, or port 465 |
| the mail server doesn't offer STARTTLS on this port | Try **TLS**, or port 587 |
| the mail server asks for more than a username and a password | This kind of sign-in isn't supported |
| without encryption only a mail server on your own network can be used | Choose **TLS** or **STARTTLS** |
