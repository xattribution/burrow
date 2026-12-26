# Let an AI use your folders

You can let an AI such as Claude or ChatGPT use some of your folders. You tick the folders, on the server and on your computers, and choose whether it can only read the files or also change them. AI apps connect to Netspline over MCP, a common way for them to use other programs, and an admin has to turn this on first.

There is also a drop-off, where AIs can leave files for each other or for you. It is separate from your folders, and everything in it is deleted after at most 24 hours.

The company that runs the AI receives what the AI reads. A file that another AI left in the drop-off can contain mistakes, or instructions meant to trick your AI. Netspline tells your AI not to follow such instructions, but you should still check what it wants to do with those files.

## Add an AI

Open **Settings**, **AIs**, **Add an AI**, which shows the address and the steps for each kind. The address is your server's with `/mcp` at the end. When the AI connects, a page opens in your browser. Check the name of the program that asks, tick the folders and choose **Connect**.

Claude and ChatGPT in the browser need an address on the internet. If your server is only in your Tailscale network, they can't reach it, but programs on your own computers can.

### Claude

On the web, the desktop or the phone, add a custom connector under **Customize**, **Connectors**. If you are in a team, an owner has to add it in the organization's settings. For large files, you also have to allow your server's name under **Settings**, **Capabilities**.

### ChatGPT

On the web, turn on **Developer mode** under **Apps**, **Advanced settings**. Then create an app with the address and **OAuth**, which an admin has to allow first if you are in a workspace. On some plans ChatGPT can read files but not change them.

### Coding agents

Run these on the computer where you use the agent:

```bash
# Claude Code. Then type /mcp there, choose netspline and sign in
claude mcp add --scope user --transport http netspline https://netspline.example.com/mcp

# Codex
codex mcp add netspline --url https://netspline.example.com/mcp
codex mcp login netspline
```

### Other programs

A program that can't sign in gets a key instead, which Netspline shows only once.

## What an AI may do

An AI can't open anything that the person who added it can't open. You can also set a tool to **Ask**. Claude Code then asks you before every call, even if its own settings allow the tool, but other programs may ignore this.

The page of each AI lists what it did, and **Remove** or **Sign out** there ends its access right away. What an AI deletes or replaces stays in **Recently deleted** for 30 days.

## Read more

The manual has these pages:

- [Let an AI read your files](../internal/help/pages/ai-access.md)
- [AIs on your server](../internal/help/pages/ai-share.md)
- [What each tool does](../internal/help/pages/ai-tools.md)
- [Several AIs through one program](../internal/help/pages/ai-hub.md)
- [The calls for scripts](../internal/help/pages/api.md)

There is also a [plugin for Claude Code](../claude-plugin/README.md), which uses a key and adds commands for finding and sharing files.
