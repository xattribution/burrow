---
title: Your recovery code
about: The one way back into your account when you have none of your devices. Make it once, keep it on paper or in a password manager.
for: computer, android
words: backup code, BR code, lost all devices, account recovery, emergency code, print code, master key, get back in
related: lost-devices, start-computer, remove-device
---

{app} has no "forgot my devices" link, because nobody but you can let a device in. That also means that nobody can help you without this code, including the people who run the server.

## Make it

1. Open **Settings**. Next to **Recovery code**, choose **Make recovery code**. If you have one, the button says **Make a new one**.

   ![Settings, with the button Make recovery code](code-row)

2. Choose **Copy** and save the code in a password manager, or choose **Print**, or write it down. The groups make it easy to check.
3. Choose **I saved it**. The code isn't shown again.

   ![The recovery code with the buttons Copy, Print and I saved it](code-show)

It says **Recovery code saved**. During the first setup the same step is called **Save your recovery code**.

On a phone, open **Devices**, tap **Recovery code**, then **Show a new code**, then **I saved it**.

![The recovery code on a phone](phone-code)

## Where to keep it

Not only on the device it's for. A password manager, a drawer, or a safe is fine. The code alone isn't enough: whoever uses it also has to sign in as you, with Google, with Apple, or with your username and password. Still, treat it like a spare key.

## When you need a new one

Making a new code ends the old one, also if it was made on another device. {app} asks **Make a new recovery code?** first.

It tells you when it's time for one:

- **Check your recovery code.** The sentence next to it says why, for example that another device replaced it.
- **Make a new recovery code.** You used the old one to get back in, or the device that made it was removed. Choose **Make a new code**.
- **Save a new recovery code** appears when you remove the device that made the current one.

If you didn't change the code yourself, look at **Devices** for one you don't know.

## Use it

When you've lost your devices, sign in on a new one and choose **Use a recovery code**. A window called **Use your recovery code** opens. [When you've lost a device](lost-devices) has all the steps.

## What happens behind it

The code is a key that your account's signed device list knows. The server never sees it. When you use it, your new device signs itself into the list with it. After that it's time for a new code, and the old one stops working then.

## If something goes wrong

| What you see | What to do |
|---|---|
| A recovery code starts with BR-. | You typed something else. A code that starts with BJ- is a [join code](join-code) |
| that code isn't complete or has a typo | Compare it group by group. Letters and digits that look alike don't matter |
| that isn't this account's current recovery code | A newer code replaced it, or it belongs to another account. Look for the newest one |
| sign in first, then use the recovery code | Sign in before you type the code, the same way as always |
| The code is lost, but you have a device | Make a new one now. The lost one stops working |
