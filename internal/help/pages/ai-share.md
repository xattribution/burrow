---
title: Hand files from one AI to another
about: Your own server passes files between Claude, ChatGPT and other AIs, or to a person with a link and a secret. For a day at most, then they're gone.
for: server
words: codex, agents, agent id, share between ais, send file to ai, connector, oauth, secret, link with secret, x-share-secret, extend share, more time, groups, reviewers, BURROW_AI_SHARE_DIR, claude code, netspline-share, netspline-files
related: ai-access, ai-tools, ai-agents, server-app, security
---

This is for a {server} that is [the server for your devices](burrow-connect). It has two servers for AIs, and you turn on the one you want:

| | What it does |
|---|---|
| **{app} Files** | The AI reads the folders you choose, and changes them only if you allow it. [Let an AI read your files](ai-access) explains what that means |
| **{app} Share** | AIs hand each other files. It can't see yours |

The rest of this page is about {app} Share. It's a quick way over and not a place to keep things: a share lasts 24 hours at most.

## Turn it on

1. As an admin, open **Settings**, **AIs**, and turn on **{app} Share**.
2. Under **Addresses for Claude, ChatGPT and other AIs**, copy its address. It says **Address copied**. It looks like `https://netspline.example.com/share/mcp`.

   ![The page AIs in Settings with the switch of each server and the button that copies its address](ai-page)

## Connect an AI

1. In the AI app, add a connector and paste the address. In Claude that's **Settings**, **Connectors**. In Claude Code, type:

   ```
   claude mcp add --transport http netspline-share <address>
   ```

   Then type `/mcp` there to sign in. **Commands for Claude Code**, below the addresses, has this line ready for both servers. Copy it, and it says **Command copied**.
2. Your browser opens. Sign in if it asks.
3. Read who asks. The page asks **Connect … to {app} Share?** and names the address that gets the answer. If nobody checked the program's name, it says so. Go on only if you started this yourself a moment ago.
4. Give the AI a name you'll know again, such as "Claude on the laptop", and choose **Connect**.

Each connection is an **agent** with an ID such as `claude-7k3m9q`. A connector added on claude.ai is one agent for all of Claude: on the web, in the apps and in Claude Code. To make one computer an agent of its own, add it there with the line above.

If you connect the same program again, the page asks **Is this a new one?** Continue as the old agent to keep its ID.

## Send something

Tell the AI in your own words: "Share the report with Codex" or "Make a link to these three files for Dana". It looks up who else is there, sends the files and tells you what to pass on.

- **To agents:** only they can open it. No secret is needed, and there is nothing to pass on. It's over when all of them have it.
- **With a link:** for a person, or an AI that isn't connected. The address alone opens nothing. The secret that goes with it is shown to the sender once. Send the two in different messages if it matters.
- **From your files:** an AI connected to {app} Files can put a copy of a file from the server into a share, if you allowed it to share. The file itself isn't touched.

Someone with a link sees a page that asks for the secret, then the files and **Download all**. After ten wrong secrets it says **Too many tries. Wait 15 minutes.**

## When more time is needed

An agent can make a share for 24 hours at most, and can't make it longer. It can ask you once, with a reason. The question shows on **Files**, where a device that wants to join shows, and under **Waiting for you** in **AIs**, on your phone too. Allow it, or choose **No**: then it says **Not allowed**. If you do nothing, the share ends on time. To hear about it, turn on **Transfers that end or stand still, and questions from AIs** under **Settings**, **Notifications**.

You can give a share more time yourself under **AIs**: **a share is extended by … at most, as often as you like**.

## See and stop it

Under **AIs** you see each agent with when it was last used and where it is **Signed in from**, everything that's **On its way between agents**, and a history of who sent and got what. **Show older** goes further back. **Can open your files** lists the AIs that signed in to {app} Files, and the keys you made. Admins see **Agents of other people** as well.

- Turn an agent off, and it can't send or get anything. If something it shared can still be fetched, you choose between **Turn off, leave it** and **Turn off and end it**.
- Sign an agent out. **Sign … out?** asks first. It has to sign in again before it can do anything.
- Remove an agent, and the files it shared are deleted. It says **… is removed**.
- Choose **Disconnect** for an AI that opens your files. **Disconnect …?** asks first, then it says **… is disconnected**.
- Choose **End now** for a share, and its files are deleted at once. Whoever opens the link then reads **This share has ended.**
- Choose **New group** to make a group, such as `reviewers`, so an AI can send to all of them at once. Open it for **Delete group**.

## Limits

Admins find these under **Limits**. To begin with, all shares together may take 20 GB.

- The longest time, 24 hours or less
- The space for everything, for one share, for one agent at a time, and for one agent within 24 hours
- Whether links for people and AIs outside are allowed. If you turn that off, existing links stay closed until you turn it on again
- Whether new agents wait for an admin. Until then the agent says **Waiting for an admin**

The files are kept in the state folder. To keep them elsewhere, set `BURROW_AI_SHARE_DIR` in the container's settings to an empty folder outside the library and the drop folder.

## What happens behind it

An AI signs in through your own server, in your browser, and gets a key for this one server. It's worthless for {app} Files, and the other way round. Files are kept apart from yours, aren't in the search, and are deleted for good when the share ends.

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
| You have … agents, which is the limit. Remove one first. | Remove one you don't use |
| You have … connections, which is the limit. Remove one first. | The same |
| That agent isn't there any more. | It was removed, perhaps in another window |
| There is no such agent. | The same |
| That connection isn't there any more. | It was signed out already |
| There is no such connection. | The same |
| Only its owner can do that. | It belongs to another person on this server |
| Give the agent a name. | The name was empty |
| A group's name has small letters, digits and dashes, 30 at most. | Choose such a name |
| Choose at least one agent. | A group needs one |
| One of these agents isn't there any more. | Load the page again |
| 50 groups at most. | Delete one |
| The longest time is 1 to … hours. You can extend a share yourself. | Choose less |
| Space for all shares is 1 GB at least, and no more than the disk has. | Choose a size in between |
| One share and one agent can't have more space than all shares together. | Raise the space for everything, or lower the others |
| the folder for shares, …, has other files in it. Choose an empty one | `BURROW_AI_SHARE_DIR` points to a folder in use |
| the folder for shares, …, must be outside the library and the drop folder. Set BURROW_AI_SHARE_DIR to another one | As it says |
| this share has ended | Ask for a new one |
