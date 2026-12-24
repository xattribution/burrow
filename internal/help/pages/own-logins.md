---
title: Let people sign in with a password
about: Make the first login with the key from the log, invite someone, set a new password for a person who forgot theirs, and leave Google or Apple behind.
for: connect
words: setup key, first launch, first setup, first login, admin, add a user, new user, invite someone, invitation, burrow-connect invite, burrow-connect reset-password, reset password for someone, BURROW_CONNECT_PASSWORDS, turn off passwords, docker exec, truenas logs
related: password, own-connect, own-connect-settings, trouble-server
---

Your [Connect server](own-connect) can sign people in by itself. It does so when neither Google nor Apple is set up, so there's nothing to turn on.

## The first login

1. Start the server and read its log: `docker compose logs connect`. On TrueNAS, open the app and choose **Logs**. Near the end is a line like this one:

   ```
   first launch: open https://connect.example.com/setup#BCDF-GHJK-LMNP-QRST to make your username and password. Setup key: BCDF-GHJK-LMNP-QRST
   ```

   Open that address. The key after the `#` goes into the field by itself. If you opened the server without it, type the **Setup key**.
2. Choose a **Username**.
3. Choose a **Password** with at least 10 characters.
4. Choose **Make login**.

   ![The page Set up this server, with the setup key, a username and a password](login-setup)

Then [sign in on your devices](password#sign-in-on-a-device).

Until someone has used the key, the log shows the same one at every start. Whoever has it can make the first login, so don't share the log before that. If Google or Apple is set up too, the sign-in page has **Make the first username** for it.

If you open {app} first, that works too: signing in on a new server leads to the same page, and goes on in {app} afterwards.

## Invite someone

Nobody can sign up by themselves. Print a link for each person, in `deploy/connect` while the server runs:

```
docker compose exec connect /burrow-connect invite
```

It says **This link lets one more person make a login. It works once, for 24 hours:** and the link. Send it only to that person, who then [makes a login](password#make-your-login). A link you've printed can't be taken back, but it ends by itself.

**Each login is its own account**, with its own devices, folders and recovery code. People on the same server don't see each other's files. If your household wants the same folders on all devices, use one login together, or add each device with a [join code](join-code).

## Set a new password for someone

```
docker compose exec connect /burrow-connect reset-password mara
```

It prints a link that sets a new password for that username. It works once, for 24 hours, and a newer one ends the one before. The old password works until the new one is saved. After that, other browsers are signed out, and the person's devices stay connected.

This is also the way back in if you forgot your own password.

On TrueNAS, run commands under **System**, **Shell**:

```
sudo docker exec $(sudo docker ps -qf name=connect) /burrow-connect invite
```

## Turn passwords on or off

`BURROW_CONNECT_PASSWORDS` in `.env` decides:

| Value | What it means |
|---|---|
| empty | On if neither Google nor Apple is set up, otherwise off. Off on a server with payments |
| `1` | On, next to Google and Apple |
| `0` | Off. Then Google or Apple has to be set up |

A server with payments doesn't take passwords at all. The log, and `burrow-connect check`, name the **ways to sign in**.

If you turn passwords off, nobody's login is deleted. It works again when you turn them on.

## Move from Google or Apple to passwords

The account and its devices can stay:

1. Set `BURROW_CONNECT_PASSWORDS=1` and restart the server with `docker compose up -d`.
2. Have each person [add a username and password](password#add-a-username-to-the-account-you-have) on the account page, while Google or Apple still works.
3. Then empty the settings for Google or Apple and restart the server.

Whoever hasn't done step 2 by then can't sign in anymore. Their devices go on working. Set Google up again to let them catch up.

## What happens behind it

The database has each username with a bcrypt hash of the password, and a hash of each open key until it's used or expired. The key in a link stands after the `#`, which browsers don't send, so it isn't in the log of a proxy.

Wrong passwords are limited for each address and each username. One address runs out long before a name does, so nobody can lock a person out from one place.

If the last login is deleted together with its account, the server is at its first launch again, and the log has a new setup key.

## If something goes wrong

| Message | What to do |
|---|---|
| nobody has the username "mara" here | Check the spelling. Capital letters make no difference |
| Nobody has a login here yet. Open this link to make the first one: | You ran `invite` before the first login. The link has the setup key |
| no database at /data/connect.db | The server hasn't run yet with this data folder. Start it first |
| The page in a link doesn't open | The server can't be reached under its address yet. Fix the DNS record, port or proxy first. The key stays the same |

If a command says "this server doesn't take passwords. BURROW_CONNECT_PASSWORDS=1 turns them on", [do that](#turn-passwords-on-or-off), restart the server, and run the command again.

[Messages on the page itself](password#if-something-goes-wrong) are with the page for the people you invite. Messages at the start are under [your own server](trouble-server#the-server-doesnt-start).
