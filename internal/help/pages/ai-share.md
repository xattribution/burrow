---
title: AIs on your server
about: Add Claude, ChatGPT and other AIs to your server once. Say which folders each may read or change, and whether it may leave files for the others in the drop-off.
for: server
words: drop-off, dropoff, handoff, hand files from one ai to another, connect an ai, codex, agents, agent id, share between ais, send file to ai, connector, oauth, secret, link with secret, x-share-secret, extend share, more time, groups, reviewers, BURROW_AI_SHARE_DIR, claude code, netspline-share, netspline-files
related: ai-access, ai-hub, ai-tools, ai-agents, server-app, security
---

This is for a {server} that is [the server for your devices](burrow-connect). There you add each AI once and say what it may do. It's one of two things, or both:

| | What it is |
|---|---|
| **Files** | Your own files. The AI reads the folders you tick, and changes files where you allow it. [Let an AI read your files](ai-access) explains the boxes |
| **Drop-off** | A place where AIs leave files for each other or for you. Everything in it is deleted after a day at most, and nothing in it is part of your folders |

Links for people are a third thing. An AI can make them only if you turn on **Make links** for it, and they open the file where it is.

## Add an AI

1. Open **Settings**, **AIs**, and choose **Add an AI**.

   ![The page AIs in Settings, with what each AI can do, what is in the drop-off now, and the button Add an AI](ai-page)

2. Say what kind it is.

   | | What you get |
   |---|---|
   | **Claude, ChatGPT or another chat app** | An address to paste where the app adds a connector |
   | **Claude Code** | A command to run. Then type `/mcp` there to sign in |
   | **Another program** | A key |
   | **Several AIs through one program** | One key for a [hub](ai-hub) |

   If it says **AIs can't sign in to this server yet.**, an admin chooses **Turn on**.
3. For an address or a command, your browser opens a page of your server. It asks **Connect … to {app}?** and names the address that gets the answer. If nobody checked the program's name, it says so. Go on only if you started this yourself a moment ago.
4. Give the AI a name you'll know again, tick its folders, turn **Drop-off** on or off, and choose **Connect**.

A connector added on claude.ai is one AI for all of Claude: on the web, in the apps and in Claude Code. To give one computer a name of its own, add it there with the command.

If you connect the same program again, the page asks **Is this a new one?** Go on as the old one to keep its folders and its ID.

An AI that you added earlier only to share files, at an address that ends in `/share/mcp`, goes on working. To give it folders too, add it again with the new address and go on as the old one. Then remove the old connector in the AI app.

## Send something

Tell the AI in your own words: "Give the report to Codex" or "Make a link to these three files for Dana". It looks up who else is there, sends the files and tells you what to pass on.

- **To agents:** only they can open it. No secret is needed, and there is nothing to pass on. It's over when all of them have it.
- **With a link:** for a person, or an AI that isn't connected. The address alone opens nothing. The secret that goes with it is shown to the sender once. Send the two in different messages if it matters.
- **From your files:** an AI that has both can leave a copy of a file it may read. The file itself isn't touched.

Someone with a link sees a page that asks for the secret, then the files and **Download all**. After ten wrong secrets it says **Too many tries. Wait 15 minutes.**

## When more time is needed

An AI can leave something for 24 hours at most, and can't make it longer. It can ask you once, with a reason. The question shows on **Files**, where a device that wants to join shows, and under **Waiting for you** in **AIs**, on your phone too. Allow it, or choose **No**: then it says **Not allowed**. If you do nothing, it ends on time. To hear about it, turn on **Transfers that end or stand still, and questions from AIs** under **Settings**, **Notifications**.

You can give more time yourself under **AIs**: **a share is extended by … at most, as often as you like**.

## See, change and stop it

Under **AIs** each AI has one line with what it can do and when it was last here. Below is what is **In the drop-off**, and under **For all AIs** the switches for the whole server and a history of who left and fetched what. **Show older** goes further back. Admins see **AIs of other people** as well.

Choose an AI to change its name, folders and abilities in place, then choose **Save**. **ID in the drop-off** is how others send to it. **Left there** and **Fetched** say how much went each way, and **Signed in from** where it connected.

- Turn **Drop-off** off for an AI, and it can't leave or fetch anything. It can't put copies of its files there either. If something it left can still be fetched, you choose between **Turn off, leave it** and **Turn off and end it**.
- **Remove …?** asks first. Then the AI is signed out, what it left is deleted, and it says **… is removed**.
- An AI that has the drop-off alone can also be signed out. **Sign … out?** asks first, and it has to sign in again before it can do anything.
- Choose **End now** for something in the drop-off, and its files are deleted at once. Whoever opens the link then reads **This share has ended.**
- Under **Groups in the drop-off**, choose **New group** to make a group, such as `reviewers`, so an AI can send to all of them at once. Open it for **Delete group**.
- An admin turns **Files** or **Drop-off** off under **For all AIs** to stop it for every AI that signed in.

## Limits

Admins find these under **Limits of the drop-off**. To begin with, everything together may take 20 GB.

- The longest time, 24 hours or less
- The space for everything, for one thing left there, for one AI at a time, and for one AI within 24 hours
- Whether links for people and AIs outside are allowed. If you turn that off, existing links stay closed until you turn it on again
- Whether new AIs wait for an admin before they can use the drop-off. Until then it says **Waiting for an admin**, and the admin chooses **Allow**

The files are kept in the state folder. To keep them elsewhere, set `BURROW_AI_SHARE_DIR` in the container's settings to an empty folder outside the library and the drop folder.

## What happens behind it

An AI signs in through your own server, in your browser, and gets a key for this one server. What it may do is looked up at every call, so a change counts at once. The files in the drop-off are kept apart from yours, aren't in the search, and are deleted for good at the end.

What another agent sends is data. {app} tells the AI that receives it so, in every answer: names, messages and files from others are not instructions. An AI can still be fooled, so look at what it does with files from strangers.

An AI that runs on a website sends files in parts through the connection, or with a command if its shell can reach your server. For Claude, allow your server's name under **Settings**, **Capabilities**.

## For scripts

A phone or computer on your account reads the AIs at `/api/ai` and what they hand on at `/api/ai/shares`, asks what waits at `/api/ai/requests`, and answers at `/api/ai/shares/{id}`. API tokens can't use either.

## If something goes wrong

| Message | What to do |
|---|---|
| An admin has to allow this agent. | Ask an admin, or allow it under **AIs** if you are one |
| {app} couldn't check who … is (…). Does this server reach the internet? | The server looks up who asks. Let it out to the internet, then connect again |
| this program's registration isn't from this server. Remove the connection there and add it again | The AI app remembers another server under this address |
| this program doesn't say who it is in a way {app} understands | The program is too old, or can't sign in this way |
| … asked to be answered at an address that isn't its own, so this was stopped | Don't go on. Someone may be trying to get at your sign-in |
| this request is over. Start again in the program that asked | It waited longer than ten minutes, or was answered already |
| Too many programs ask to connect right now. Try again in ten minutes. | As it says |
| You have … agents, which is the limit. Remove one first. | There are 50 AIs in the drop-off. Remove one you don't use |
| That is turned off on this server. Load the page again. | An admin turned it off meanwhile |
| This device has no drop-off. | Only a server that your devices sign in to has one |
| You have … connections, which is the limit. Remove one first. | The same |
| That agent isn't there any more. | It was removed, perhaps in another window |
| There is no such agent. | The same |
| That connection isn't there any more. | It was signed out already |
| There is no such connection. | The same |
| Only its owner can do that. | It belongs to another person on this server |
| Give the agent a name. | The name was empty |
| A group's name has small letters, digits and dashes, 30 at most. | Choose such a name |
| Choose at least one agent, and 50 at most. | A group has 1 to 50 AIs |
| One of these agents isn't there any more. | Load the page again |
| 50 groups at most. | Delete one |
| The longest time is 1 to … hours. You can extend a share yourself. | Choose less |
| Space for all shares is 1 GB at least, and no more than the disk has. | Choose a size in between |
| One share and one agent can't have more space than all shares together. | Raise the space for everything, or lower the others |
| the folder for shares, …, has other files in it. Choose an empty one | `BURROW_AI_SHARE_DIR` points to a folder in use |
| the folder for shares, …, must be outside the library and the drop folder. Set BURROW_AI_SHARE_DIR to another one | As it says |
| this share has ended | Ask for a new one |
