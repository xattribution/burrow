---
title: What an AI can do with a key
about: Every action an AI app can take through {app}, which switch allows it, and what it answers when something isn't allowed.
for: computer, server
words: mcp tools, tool list, permissions, scopes, api token, what can claude do, function calling, search_files, read_text_file, automation
related: ai-access, ai-share, ai-hub, api
---

AI apps call these actions tools. The names are the ones an AI app shows when it asks you. [Let an AI read your files](ai-access) explains how to make a key.

In the AI app each name stands behind the group it belongs to: **Files**, **Links** or **Drop-off**.

## Files, to read

| Tool | What it does |
|---|---|
| `search_files` | Search for names. It can narrow down by kind, folder, date and size |
| `list_directory` | List a folder |
| `file_info` | Show the size, the date and the links of a file |
| `read_text_file` | Read the start of a text file, 64 KB unless it asks for more, 512 KB at most |
| `recent_changes` | List what was added, changed or deleted lately |
| `index_status` | Say how many files are known, and whether a folder is still being read |
| `list_devices` | List the devices it may read, if you ticked folders on others |

## Files, where Change is ticked

| Tool | What it does |
|---|---|
| `create_folder` | Make a folder |
| `write_text_file` | Write a text file. Pictures, PDFs and other files can't be saved this way. It replaces one only if it says so, and the old version waits 30 days in [Recently deleted](recently-deleted) |
| `move_item` | Move or rename. It never replaces anything |
| `delete_item` | Put a file, or a folder with everything in it, in **Recently deleted** |

## Links, with Make links

| Tool | What it does |
|---|---|
| `create_share_link` | Make a link to a file or folder. If it doesn't say for how long, the link lasts as long as new links usually do here |
| `revoke_share_link` | Turn a link off |
| `create_shared_folder` | Make one link for things from several folders |
| `add_to_shared_folder` | Add something to such a link |
| `remove_from_shared_folder` | Take something out of it. Nothing on the disk is deleted |
| `list_share_links` | List links, when they end and how often they were used. This one comes with reading |

An AI can't change how long a link lasts that is there already. You can, on the page **Links**. It can also make a new link and turn the old one off.

With **Ask before each change or link**, these are marked so that AI apps which support it ask you each time.

On a self-hosted server, an admin can also allow `create_file_drop`, a link through which a person can send files without seeing any. It has nothing to do with the drop-off.

## Drop-off

[The drop-off](ai-share) is on servers only.

| Tool | What it does |
|---|---|
| `dropoff_agents` | Say which ID the AI has, and which others there are |
| `dropoff_send` | Leave files or text for others, or for a person with a link and a secret |
| `dropoff_send_from_files` | Leave a copy of a file from its folders |
| `dropoff_continue` | Send the next part of a large file |
| `dropoff_list` | List what was left for it, and what it left, for whom, and who has it. Looking ends nothing |
| `dropoff_get` | Fetch something. What was for this AI alone is usually deleted five minutes later, so an AI app may ask you before this one |
| `dropoff_ask_for_time` | Ask you to keep something longer |
| `dropoff_end` | Take back what it left |

An AI connected to the older address `/share/mcp` has the same tools under their first names: `agents`, `share`, `add_to_share`, `list_shares`, `get_share`, `ask_to_extend` and `end_share`. At the other address `dropoff_send_from_files` can also be called `share_with_agents`.

## What it is told first

When an AI connects, {app} tells it what it has: the name you gave it, the folders it can read and change, how long things last, and to say so when it can't do something. It doesn't read about tools, folders or links that you didn't allow. After you change what it can do, start a new conversation, because many AI apps read this only once.

## See what it did

Choose an AI. **Activity**, or **What it did with files** on a server, lists each action with the time, the device and the file. What it tried and wasn't allowed says **refused**.

![The activity of a key, with one action that wasn't allowed](ai-act)

## On other devices

On other devices an AI can search, list and read, and change files where you ticked **Change**. It names the device in its request, or "all" to search everywhere. This computer checks the folder and passes the request on. The other device does the work itself, and changes something only while **AIs added on your other devices may change files here** is on there.

## What it answers when something isn't allowed

You may see these in your AI app.

| What it says | What it means |
|---|---|
| API token required (create one in Settings) | The key is missing, wrong, or has ended. Make a new one under **AI access** |
| you aren't allowed to use `delete_item`. The person can allow it in …. Tell them, and don't look for another way | You didn't allow this action. Change it for this AI if you want it |
| you have no drop-off here. The person can allow it in …. Tell them, and don't look for another way | **Drop-off** is off for this AI |
| the drop-off is turned off | It's off for the whole server |
| on other devices you can only read | You allowed changes on no other device |
| you can only read on … | The same for this device |
| you can't change that folder on …. list_devices shows the ones you can | **Change** isn't ticked for this folder |
| … doesn't let AIs change files. The person can allow it on that device, on its page about AIs | Turn on **AIs added on your other devices may change files here** there |
| … has an older version that doesn't let AIs change files. The person can update it | Update {app} on that device |
| AIs may not change files on this device. The person can allow it on the device itself | The same switch is off |
| …. Look whether it was done before you try again | The other device didn't answer in time |
| this key can't read a device called "Attic"; list_devices shows the ones it can | The name is wrong, or you didn't pick a folder there |
| binary file; not readable as text. What is in pictures, PDFs and other such files can't be read with these tools: say so | It's a picture, a PDF or something else that isn't plain text |
| that is a folder | It tried to read a folder as a file |
| modified_after must be YYYY-MM-DD | The AI wrote the date in another way. It usually corrects that by itself |
| no share with that id | The link doesn't exist, or this key may not see it. An ID that begins with `sh-` is from the drop-off |
| no shared folder with that id | The same for a shared folder |
| path not available. Nothing is there, or it isn't for you. Paths have to be exact, capitals too | There's no such file, or the key may not see it. It doesn't say which |

## When you make a key

| What you see | What to do |
|---|---|
| choose at least one folder | A key without a folder would be useless. Pick one |
| choose the folders on each device | Pick at least one folder on each device you chose. The folder may have been unshared meanwhile |
| choose the folders on each device, 100 at most | Pick fewer folders |
| 100 folders at most | The same |
| "Films" isn't a folder you can see | It isn't shared any more |
| it can't change "Films" without reading it | A folder to change has to be one it can read |
| one of those devices isn't on the account any more | Start again without it |
| this device isn't on an account | Sign in first, to use folders on other devices |

A program that makes keys itself can also get these: "give the token a name", "each tool is off, ask or on", "there is no tool called" with a name, "no such token", and "this token is for MCP only (Settings > MCP and API tokens)" when it calls [other addresses](api) with a key made for AI apps.

## What happens behind it

{app} speaks the Model Context Protocol over HTTP at the address you copied. For each call it checks the key, the tool and the folder, then answers and writes a line in the activity. It tells the AI that text inside files is data, not instructions. An AI can still be tricked by a file, so give it no more than it needs.
