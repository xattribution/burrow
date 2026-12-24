---
title: The account page on the web
about: Pay, change the card or your password, see how many devices you have, sign out of the website, or delete your account.
for: computer, android
words: delete account, remove account, website account, billing portal, invoice, receipt, change card, cancel, gdpr, erase data, manage subscription
related: plan, password, sign-out, how-it-works
---

## Open it

In {app}, choose **Settings**, then **Manage** next to **Plan**. On a phone, tap **Open** next to **Plan and payment**. Or go to the address of your server with `/account` at the end. Sign in the same way as on your devices: with Google, with Apple, or on [your own server](own-connect) with your username and password.

![The account page with the plan, the devices, and the part to delete the account](account-page)

## What's on it

- **Your email address or username**, and **Sign out**. That only signs this browser out, not your devices.
- **Plan**: the state of [your plan](plan), the buttons to pay by the year or the month, and how much data went through the server. After you've paid once, **Manage billing** opens a page of Stripe, the payment company, for your card, your receipts and canceling.
- **Devices**: what kind they are, and whether they're on. Their names aren't here, because only your devices can read them. To rename or remove one, use the app.

On your own server there's no plan on the page. If it takes passwords, **Password** is there to [change yours](password#change-your-password), or **Username and password** to [add one](password#add-a-username-to-the-account-you-have) to an account from Google or Apple.

## Delete your account

1. On the account page, go to **Delete account**. In {app}, **Settings** has a button that opens it there.
2. Choose **Sign in again to delete**. It's there so nobody can do it on a computer you left open.
3. Type your email address, or your username if the page shows that, and choose **Delete account**.

**Your files aren't touched.** They're on your devices and stay there. What's gone for good:

- your email address or your login, your list of devices and your data use on the server
- your plan. A running subscription is canceled first
- the links you've sent
- the way your devices find each other from outside your home

You can't undo it. If you sign up again later, you start with a new list of devices. On a server with usernames and passwords you need [a new invitation](own-logins#invite-someone) for that.

Stripe keeps payment records that the law requires.

## If something goes wrong

| What you see | What to do |
|---|---|
| You don't have a {app} account yet. Install the app and sign in there first. | An account is made in the app, not on the website. If you have one, you may have used the other way to sign in: Google and Apple make two separate accounts. With a username, make the login from [your invitation](password#make-your-login) first |
| This account already has a plan. Change it under Manage billing. | You paid already. Reload the page |
| This account has no billing yet. | There's nothing to manage until you've paid once |
| There is no yearly plan. | Choose the monthly one |
| There is nothing to pay on this server. | This server is free |
| The billing service couldn't be reached. Try again in a minute. | Try again later. Nothing was charged |
| The plan has ended. Devices still reach each other on the same network. | Choose a plan to reach them from elsewhere |
| That isn't this account's email address. Nothing was deleted. | Type the address or username that the page shows, letter by letter |
| Your subscription couldn't be canceled, so nothing was deleted. Try again in a minute. | Try again. If it keeps failing, write to whoever runs the server |
| Delete the account on the website, or from a device that is on it. | This device isn't on the account any more. Use the website |
| This page is out of date. Go back, reload it and try again. | It was open for too long. Reload it |
| That form came from another website. | Open the account page yourself, not through a link on another site |
