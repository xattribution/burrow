---
title: Several AIs through one program
about: Some programs connect to an MCP server once and let all their AIs use it. Give such a hub one key, and {app} still tells the AIs apart.
for: server
words: hub, gateway, mcp gateway, mcp proxy, router, crew, agent team, orchestrator, multiple agents one key, {app}-Agent, _meta, impersonate, one connection for many ais
related: ai-share, ai-access, ai-tools
---

A hub is a program that connects to MCP servers for many AIs at once. It keeps one key and passes on what each AI asks. With the name of the AI in each call, every one of them has an ID of its own in the drop-off, and the history says who did what.

## Connect a hub

1. Open **Settings**, **AIs**, **Add an AI**, and choose **Several AIs through one program**.
2. Give it the hub's name, tick the folders, and turn **Drop-off** on. This holds for all its AIs together.
3. Choose **Make key**. In the hub, add an MCP server of the kind "Streamable HTTP" with the address, and the key in the header `Authorization: Bearer` followed by the key.
4. If it says **Keys don't work at this address yet** next to the key, an admin chooses **Turn on**. Without it no key works at the server's address, whether the hub is at home or not.
5. If the hub can, let it say which AI is calling, in one of the ways below. If it can't, tell each AI to give its name.

A key you already have becomes one for a hub with **Several AIs use this key**.

## How the hub names an AI

{app} looks in this order:

| Where | How |
|---|---|
| In the call | `"_meta": {"netspline/agent": "Reviewer"}` in the `params` of `tools/call` |
| In a header | `{app}-Agent: Reviewer` |
| In the inputs | `as: "Reviewer"`. Every tool has this input with such a key, so the AI can fill it in by itself |

The same name is always the same AI. Capitals don't matter, and a name has 40 characters at most. Without a name, the call comes from the hub itself, as with any other key. The AI doesn't see what was left for it under its name then, and the answer says so.

## What a name is worth

- A named AI never has more than the key: the same folders, and the limits of the drop-off count for all of them together.
- It is shown with the hub's name, such as "Reviewer (Crew)", so it can't pass for an AI that signed in itself. What is left for "Claude" isn't opened by an AI behind a hub that calls itself Claude.
- Between its own AIs {app} believes the hub. If the hub says one name and the AI another, the call is refused.

Choose the hub under **AIs** to see its AIs under **AIs that use this key**. Turn one off there, and calls with its name are refused. Turn **Drop-off** off for the hub, and it's off for all of them.

## Limits

- 30 AIs for one key, and 50 in the drop-off altogether
- 600 calls a minute with one key

## If something goes wrong

These go to the AI, which should tell you.

| Message | What to do |
|---|---|
| You gave no name, so this is only about the connection itself, not about you. Call again with your name in `as` | The AI looked in the drop-off without saying who it is. Tell it to give its name, or let the hub do it |
| the program says that you are …, so you can't go by …. Leave … out | The AI gave another name than the hub. It can leave the name to the hub |
| … AIs use this key already, which is the limit. The person can remove one in … | Remove those that aren't used any more. A hub that makes up a new name each time runs into this |
| this agent is turned off, or waits until it is allowed in …. Tell the person | Turn it on under **AIs**, or ask an admin to allow it |
| 600 calls a minute at most with this key; wait a minute | It goes on after a minute |

## What happens behind it

{app} keeps no secret for each name. The key is what counts, so whoever has the hub's key can use any of its names. Treat it like a password, and give two hubs two keys.
