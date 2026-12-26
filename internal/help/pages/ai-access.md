---
title: Let an AI read your files
about: Let one AI app search and read the folders you tick, on any of your devices, and change files where you allow it. You can end it whenever you want.
for: computer
words: claude, chatgpt, mcp, mcp server, api key, access token, connect an ai, assistant, revoke a key, ai permissions, model context protocol, claude desktop, cursor, copilot, gemini, turn off ai access, key stopped working
related: ai-share, share-folder, drive
---

## Make a key

1. Open **AI access**. On a server that you use in the browser it's **Settings**, **AIs**, **Add an AI**, **Another program**. AIs that sign in there need no key: [AIs on your server](ai-share).
2. Choose **Make a key**. Until there is one, the page says **No AI can read your files**.

   ![The page AI access before any key has been made](ai-start)

3. Give it a name. The name is only for you, so you know later which AI is which.
4. Under **Files**, tick the folders. Open a device or a folder to get to the ones inside, as deep as it goes, or look one up with **Find a folder**. A long list shows 200 folders at a time, and **Show 200 more** brings the next.
5. Choose when the **Key ends after**, 30 days if you change nothing, then choose **Make key**. The line above the button says what the AI can do, such as "Claude can read the folder Taxes on Atlas". With several folders it says how many.

   ![Making a key: a name for it, the folders it may read or change on each device, and the button Make key](ai-make)

6. Choose **Copy key** and paste it into your AI app, where it asks for a token. It isn't shown again.
7. Choose **Copy address** and paste it where the app asks for the address of an MCP server. For an app with a settings file, **Copy configuration** has both in one.

   ![The finished key and the address to paste into the AI app](ai-key)

MCP is the common way for AI apps to use other programs. An app that runs on the same computer can use the address. An AI that only runs on a website can't reach it.

On a server it may say **Keys don't work at this address yet** under the address. An admin chooses **Turn on** there, and it says **Keys work there now**. This counts for all keys of the server, also from the internet. It's the same switch as **AI keys** under **Settings**, **Addresses**.

## Read and change

Each folder has two boxes.

| You tick | What the AI can do |
|---|---|
| Nothing | It doesn't see the folder |
| **Read** | Search for names, list folders, and read text files in it |
| **Change** | Also write, move and delete files in it. Deleted files, and the earlier version of a file it writes over, wait 30 days in **Recently deleted** |

A tick counts for everything inside. To let an AI into one project only, open the folder **Projects** and tick that project alone. **Projects** then has a dash and the name of what is ticked in it. Below a folder that it may read you can still allow changes in one of the folders inside.

A key can also have every folder of the device it's made on: tick the device itself. Then folders you share later count too.

- **Make links** lets it make web links to files in the folders on this device, so that people can open them.
- **Ask before each change or link** makes AI apps that support it ask you every time.

## On your other devices

An AI can read on all your computers and servers. It can change files on another device only if you allow it there: open **AI access** on that device, or **Settings**, **AIs** on a server, and turn on **AIs added on your other devices may change files here**. Until then only **Read** can be ticked, and it says **Only reading, until changes are allowed on the device itself**.

## See what it did, change it, or stop it

Choose an AI in the list. You see what it can do, when it was **Last here**, when the **Key ends**, and everything it did with files. Change what is ticked and choose **Save**. The AI goes on with the same key. **Choose each tool** decides about single actions.

Choose **Remove**, and **Remove …?** asks first. That ends the key at once, and {app} says that it **is removed**. It can't be brought back, so make a new one if you need it later.

![One key, with what it can do, and the boxes to change it](ai-off)

## Before you do

**What an AI reads is sent to the company that runs it.** Removing a key stops it from reading more, but can't take back what it has read. So don't give it folders with passwords, medical papers or other people's data, unless you've thought about it.

## What happens behind it

The key and the list of what it may do stay on this computer. Each time the AI asks for something, {app} checks the key, the folder and the action, and writes it down in the activity list. For a file on another device, this computer fetches it and hands it on, so this computer has to be on, and the other one too.

## Limits

- A key reads text. It can find pictures, films and other files, but not look inside them.
- Phones can't be picked, because an AI can only use folders on computers and NAS devices.
- A folder you share later isn't added to a key by itself, unless you ticked the whole device.

## If something goes wrong

| What you see | What to do |
|---|---|
| Tick a folder. | A key without folders would be useless. Tick one, on any device |
| Tick a folder, or turn Files off. | The same, on a server with a drop-off |
| Turn on Files or Drop-off. | With both off, the AI could do nothing |
| **No folders in here** | [Share a folder](share-folder) first, or tick one on another device |
| …. Its folders can be ticked when it can be reached. | The device is off or out of reach. Turn it on and choose it again |
| **No folder has that name** | Try a part of the name. Devices that are off aren't searched |
| **The keys couldn't be read** | {app} is busy or has stopped. Choose **Try again** |
| **This key isn't here any more** | It was removed, perhaps in another window. The others are in the list |
| The AI app says that it isn't authorized | The key has ended or was removed, or a part of it is missing. Make a new one and paste all of it |
| The AI can't find a file you can see | Check that its folder is ticked for this key, and that the device it's on is reachable |
