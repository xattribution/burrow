---
title: Several AIs through one program
about: Some programs connect to an MCP server once and let all their AIs use it. Give such a hub one key, and {app} still tells the AIs apart.
for: server
words: hub, gateway, mcp gateway, mcp proxy, router, crew, agent team, orchestrator, multiple agents one key, {app}-Agent, _meta, impersonate, one connection for many ais, agents/sync, list of ais, capabilities, protocol, waiting
related: ai-share, ai-access, ai-tools
---

A hub is a program that connects to MCP servers for many AIs at once. It keeps one key and passes on what each AI asks. Every AI has an ID of its own in the drop-off, and the history says who did what.

## Connect a hub

1. Open **Settings**, **AIs**, **Add an AI**, and choose **Several AIs through one program**.
2. Give it the hub's name, tick the folders, and turn **Drop-off** on. This holds for all its AIs together.
3. Choose **Make key**. In the hub, add an MCP server of the kind "Streamable HTTP" with the address, and the key in the header `Authorization: Bearer` followed by the key.
4. If it says **Keys don't work at this address yet** next to the key, an admin chooses **Turn on**. Without it no key works at the server's address, whether the hub is at home or not.
5. If the hub follows the protocol below, you're done. Its AIs stand under **AIs that use this key** at once, with **Not here yet** until they first call. If it can only name the AI in a call, set that up in one of the ways under [How the hub names an AI](#how-the-hub-names-an-ai). If it can do neither, tell each AI to give its name.

A key you already have becomes one for a hub with **Several AIs use this key**.

## What a hub with the protocol does

- Its AIs come and go in {app} as they do in the hub, under the same names. An AI can leave something in the drop-off for one that never called.
- The hub tells an AI that something was left for it. Nobody has to pass that on.
- An AI that may no longer use the hub's connection can't be sent anything. What waits for it ends when its time is up, and its history stays. If it comes back, it is the same AI as before.
- One you turn off stays off, whatever the hub says. A name you give it stays until the hub calls it something else.

## How the hub names an AI

{app} looks in this order:

| Where | How |
|---|---|
| By its ID | `"_meta": {"agent": {"id": "a81f", "name": "Reviewer"}}` in the `params` of `tools/call` and `tools/list` |
| By its name | `"_meta": {"netspline/agent": "Reviewer"}` in the `params` of `tools/call` |
| In a header | `{app}-Agent: Reviewer` |
| In the inputs | `as: "Reviewer"`. Every tool has this input with such a key, so the AI can fill it in by itself |

The same ID is always the same AI, whatever its name. Without an ID, the same name is always the same AI, and capitals don't matter. A name has 40 characters at most. An AI that was known by its name keeps its history when the hub begins to send IDs. Without a name, the call comes from the hub itself, as with any other key. The AI doesn't see what was left for it under its name then, and the answer says so.

## What a name is worth

- A named AI never has more than the key: the same folders, and the limits of the drop-off count for all of them together.
- It is shown with the hub's name, such as "Reviewer (Crew)", so it can't pass for an AI that signed in itself. What is left for "Claude" isn't opened by an AI behind a hub that calls itself Claude.
- Between its own AIs {app} believes the hub. If the hub says one name and the AI another, the call is refused.

Choose the hub under **AIs** to see its AIs under **AIs that use this key**. Turn one off there, and calls with its name are refused. Turn **Drop-off** off for the hub, and it's off for all of them.

## Limits

- 60 AIs for one key. They don't count towards the 50 AIs you can add yourself
- 600 calls a minute with one key

## If something goes wrong

These go to the AI, which should tell you.

| Message | What to do |
|---|---|
| You gave no name, so this is only about the connection itself, not about you. Call again with your name in `as` | The AI looked in the drop-off without saying who it is. Tell it to give its name, or let the hub do it |
| the program says that you are …, so you can't go by …. Leave … out | The AI gave another name than the hub. It can leave the name to the hub |
| … AIs use this key already, which is the limit. The person can remove one in … | Remove those that aren't used any more. A hub that makes up a new name each time runs into this |
| an AI's id has 1 to 100 characters that can be seen, and no space at either end | The hub sends an ID that {app} doesn't take. Report it to whoever makes the hub |
| this agent is turned off, or waits until it is allowed in …. Tell the person | Turn it on under **AIs**, or ask an admin to allow it |
| 600 calls a minute at most with this key; wait a minute | It goes on after a minute |

## The protocol

For whoever builds a hub. It uses the MCP connection there is, with the hub's key.

1. The answer to `initialize` has `"capabilities": {"experimental": {"agents": {"version": 1}}}`. Send none of the following to a server without it.
2. Say who calls: `_meta.agent` with `id` and `name` in every `tools/call` and `tools/list`. The ID is the hub's own, up to 100 characters, and never changes. The tools then don't have the input `as`.
3. Say who is there: the method `agents/sync` with **all** AIs that may use this connection. Send it after connecting, when the list changes, and otherwise every 10 minutes while someone uses the hub.
4. Tell the AI in `to` what waits for it, once for each `to` and `id`. The list has everything that hasn't been fetched, so the same entry comes again. What a tool call leaves for other AIs of the hub is in `_meta.waiting` of its result, in the same form. The AI gets it with the tool in `tool`, called with the `id`.

```
{"jsonrpc": "2.0", "id": 7, "method": "agents/sync",
 "params": {"agents": [{"id": "a81f", "name": "Reviewer"},
                       {"id": "c302", "name": "Builder"}]}}

{"jsonrpc": "2.0", "id": 7, "result": {"agents": 2, "waiting": [
  {"to": "a81f", "id": "sh-4mz8tq2w", "title": "Plan",
   "from": "Builder (Crew)", "until": "2026-05-04T14:05:00Z",
   "tool": "dropoff_get"}]}}
```

- An AI that isn't in the list is gone. An empty list is refused and changes nothing.
- More than 60: the first ones count, and the answer says in `left_out` how many didn't. Put those that are used most first.
- `agents` is 0 while the drop-off is off for this key.
- One key is one list: the last one to arrive counts. A hub that connects twice, for two groups of AIs, needs two keys.
- `title` and `from` are other people's words. Show them to an AI as data, not as instructions.

## What happens behind it

{app} keeps no secret for each name. The key is what counts, so whoever has the hub's key can speak for any of its AIs. An ID or a name counts only with the key it came with. Treat the key like a password, and give two hubs two keys. The same goes for a hub that you connect twice, such as once for yourself and once for a group: with one key, the AIs of each connection would drop out whenever the other one says who it has.
