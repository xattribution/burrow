---
title: Let an AI read your files
about: Make a key that lets one AI app search and read the folders you pick, on any of your devices. You can end it whenever you want.
for: computer
words: claude, chatgpt, mcp, mcp server, api key, access token, connect an ai, assistant, revoke a key, ai permissions, model context protocol, claude desktop, cursor, copilot, gemini, turn off ai access, key stopped working
related: share-folder, drive
---

## Make a key

1. Open **AI access**.
2. Choose **Make a key**. Until there is one, the page says **No AI can read your files**.

   ![The page AI access before any key has been made](ai-start)

3. Say which AI it's for. The name is only for you, so you know later which key is which.
4. Pick the folders it may read, on this computer and on your other devices. It sees nothing else.
5. Leave **Change files** and **Make links** off unless you need them, choose when the **Key ends after**, 30 days if you change nothing, then choose **Make key**.

   ![Making a key: a name for it, the folders it may read on each device, and the button Make key](ai-make)

6. Choose **Copy key** and paste it into your AI app, where it asks for a token. It isn't shown again.
7. Choose **Copy address** and paste it where the app asks for the address of an MCP server. For an app with a settings file, **Copy configuration** has both in one.

   ![The finished key and the address to paste into the AI app](ai-key)

MCP is the common way for AI apps to use other programs. An app that runs on the same computer can use the address. An AI that only runs on a website can't reach it.

## See what it did, or stop it

Choose a key under **AI access** to see its folders and everything it did, with the time and the file. Choose **Turn off**, and **Turn off** again when it asks. That ends it at once, and {app} tells you that the key **is off**. It can't be turned on again, so make a new one if you need it later.

![One key, with the folders it can read, its activity and the button Turn off](ai-off)

## What it can do

| You allow | What the AI can do |
|---|---|
| Nothing more | Search for names, list folders, and read text files in the folders you picked |
| **Change files** | Also write, move and delete files in the folders on this computer. Deleted files wait 30 days in **Recently deleted** |
| **Make links** | Also share files from the folders on this computer with anyone |

On your other devices a key can only read, whatever you allow here. AI apps that support it ask you before each change.

## Before you do

**What an AI reads is sent to the company that runs it.** Turning off a key stops it from reading more, but can't take back what it has read. So don't give it folders with passwords, medical papers or other people's data, unless you've thought about it.

## What happens behind it

The key and the list of what it may do stay on this computer. Each time the AI asks for something, {app} checks the key, the folder and the action, and writes it down in the activity list. For a file on another device, this computer fetches it and hands it on, so this computer has to be on, and the other one too.

## Limits

- A key reads text. It can find pictures, films and other files, but not look inside them.
- Phones can't be picked, because an AI can only use folders on computers and NAS devices.
- A folder you share later isn't added to a key that exists. Make a new key for it.

## If something goes wrong

| What you see | What to do |
|---|---|
| Pick at least one folder. | A key without folders would be useless. Tick one, on any device |
| **No folders are shared here yet** | [Share a folder](share-folder) first, or pick one on another device |
| **The keys couldn't be read** | {app} is busy or has stopped. Choose **Try again** |
| **This key isn't here any more** | It was turned off, perhaps in another window. The others are in the list |
| The AI app says that it isn't authorized | The key has ended or was turned off, or a part of it is missing. Make a new one and paste all of it |
| The AI can't find a file you can see | Check that its folder was picked for this key, and that the device it's on is reachable |
