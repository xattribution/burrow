# AIs

You can let an AI such as Claude or ChatGPT use some of your folders. Netspline connects to AI apps over MCP, a common way for them to use other programs. It is off until an admin turns it on.

An AI can use your own files on the server and on your computers, in the folders you tick. You choose separately whether it may read them and whether it may change them.

There is also a drop-off, where AIs can leave files for each other or for you. It is separate from your folders, and everything in it is deleted after at most 24 hours.

What an AI reads goes to the company that runs it. Files left by another AI can be wrong, or written to trick yours. Netspline marks them as data, but you should still check what your AI wants to do with them.

## Add an AI

Open **Settings**, **AIs**, **Add an AI**, which shows the address and the steps for each kind. The address is your server's with `/mcp` at the end. When the AI connects, a page opens in your browser. Check the name of the program that asks, tick the folders and choose **Connect**.

Claude and ChatGPT in the browser need an address on the internet. If your server is only in your Tailscale network, they can't reach it, but programs on your own computers can.

### Claude

On the web, the desktop or the phone, add a custom connector under **Customize**, **Connectors**. In a team, an owner adds it in the organization's settings. If you work with large files, also allow your server's name under **Settings**, **Capabilities**.

### ChatGPT

On the web, turn on **Developer mode** under **Apps**, **Advanced settings**. Then create an app with the address and **OAuth**. In a workspace, an admin has to allow it. On some plans, ChatGPT can only read.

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

A program that can't sign in gets a key instead. Netspline shows the key only once.

## What an AI may do

An AI can't reach more than the person who added it. If you set a tool to **Ask**, Claude Code asks you before every call, whatever its own settings say. Other programs may not ask.

The page of each AI lists what it did, and **Remove** or **Sign out** there ends its access right away. What an AI deletes or replaces stays in **Recently deleted** for 30 days.

## Read more

The manual has these pages:

- [Let an AI read your files](../internal/help/pages/ai-access.md)
- [AIs on your server](../internal/help/pages/ai-share.md)
- [What each tool does](../internal/help/pages/ai-tools.md)
- [Several AIs through one program](../internal/help/pages/ai-hub.md)
- [The calls for scripts](../internal/help/pages/api.md)

There is also a [plugin for Claude Code](../claude-plugin/README.md), which uses a key and adds commands for finding and sharing files.
