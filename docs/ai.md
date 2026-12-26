# AIs

Netspline can give an AI access to some of your folders. It talks to AI apps over MCP, the common way for them to use other programs. It is off until an admin turns it on.

| | |
|---|---|
| **Files** | Your own files in the folders you tick, on the server and on your computers. Reading and changing are ticked apart |
| **Drop-off** | A place where AIs leave files for each other or for you. Everything there is deleted after 24 hours at most, and nothing there is part of your folders |

What an AI reads goes to the company that runs it. Files that another AI leaves can be wrong or meant to trick yours. Netspline marks them as data, but look at what your AI wants to do with them.

## Add one

**Settings**, **AIs**, **Add an AI** has the address and the steps for each kind. The address is your server's, with `/mcp` at the end. In the browser page that opens, check the name of the program that asks, tick the folders and choose **Connect**.

**Claude** (web, desktop, phone): add a custom connector under **Customize**, **Connectors**. In a team, an owner adds it in the organization's settings. For large files, also allow your server's name under **Settings**, **Capabilities**.

**ChatGPT** (web): turn on **Developer mode** under **Apps**, **Advanced settings**, then create an app with the address and **OAuth**. In a workspace, an admin has to allow it. Some plans let it only read.

**Coding agents**, on the computer they run on:

```bash
# Claude Code. Then type /mcp there, choose netspline and sign in
claude mcp add --scope user --transport http netspline https://netspline.example.com/mcp

# Codex
codex mcp add netspline --url https://netspline.example.com/mcp
codex mcp login netspline
```

**Other programs** that can't sign in get a key. It is shown once.

Claude and ChatGPT in the browser need an address on the internet. A server that is only in your Tailscale network can't be reached by them, but programs on your own computers can use it.

## Keep it in hand

- An AI never reaches further than the person who added it.
- **Ask** on a tool makes Claude Code ask you before every call, whatever its own settings say. Other programs may leave that out.
- The page of each AI lists what it did. **Remove** or **Sign out** ends its access at once.
- What it deletes or replaces waits 30 days in **Recently deleted**.

## More

In the manual: [Let an AI read your files](../internal/help/pages/ai-access.md), [AIs on your server](../internal/help/pages/ai-share.md), [What each tool does](../internal/help/pages/ai-tools.md), [Several AIs through one program](../internal/help/pages/ai-hub.md), and [the calls for scripts](../internal/help/pages/api.md).

There is also a [plugin for Claude Code](../claude-plugin/README.md) that uses a key and adds commands for finding and sharing.
