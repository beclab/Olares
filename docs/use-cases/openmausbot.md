---
outline: [2, 3]
description: Connect OpenMausBot to a chat model on Olares and keep a packing record in a conversation you can reopen.
head:
  - - meta
    - name: keywords
      content: "Olares, OpenMausBot, local chat model, bot conversations, task history"
app_version: "0.0.7"
doc_version: "1.0"
doc_updated: "2026-12-10"
---

# Keep a packing record with OpenMausBot

With OpenMausBot, you can give each task its own conversation with a bot. For a packing job, keep the batch code, starting quantity, and reservations in one thread. When the next shipment goes out, reopen that thread and the bot can use the earlier messages to update the count.

## Learning objectives

- Start a conversation using the Router `default-chat` route.
- Pair a browser and start a task with a bot.
- Reopen the task and update its record without re-entering the starting figures.

## Before you begin

Use an AMD64 Olares node running version 1.12.7 or later. For the default connection, Olares Router must have a working `default-chat` route. An administrator can check which model serves it in Router or run `olares-cli router route list --kind default`.

This guide covers the test-market Chart 0.0.7 for OpenMausBot 0.1.200. Ask your administrator for access to this version if it is unavailable in your Market source. The Olares edition supports text conversations. Local shell commands, command-based MCP tools, and browser control are disabled.

## Install with the default settings

1. Open **OpenMausBot** in Market and select **Install**. Leave all three model fields at their defaults. OpenMausBot uses the shared Olares Router entrance (`http://3a77b15d.shared.olares.com/v1`) and the `default-chat` route. You can leave the API key blank.
2. Open OpenMausBot from Launchpad. Sign in to Olares if prompted.

## Pair your browser

On the first visit, OpenMausBot asks for a pairing code and a device name. If you do not administer the installation, ask the administrator for a short-lived pairing code.

To generate one as the administrator, run the following commands on a computer where `olares-cli` is signed in to the same Olares account. Find the OpenMausBot workload in [Control Hub](../manual/olares/controlhub/manage-workload.md) and copy its namespace for `<namespace>`. Use the running Pod name from the first command for `<pod>`.

```sh
olares-cli cluster pod list -n <namespace>
olares-cli cluster pod exec <namespace>/<pod> -c openmausbot -- node /app/dist-server/openmausbot.js pair --label "Browser" --ttl 5m
```

Enter the code on the pairing page, give the browser a recognizable name, and select **Connect**. The bot list opens when pairing succeeds.

## Update a packing record across visits

1. Create a bot from the sidebar and keep its default model. The new bot inherits `default-chat`. Start a conversation for the batch and send this message:

   > Batch P-17 has 12 boxes of four items. Record the batch code and starting quantity.

2. Check that the reply includes `P-17` and **48 items**. In the same thread, send:

   > Reserve six items for pickup. How many are still available?

3. After the bot reports **42 items**, close the page. On your next visit, open the same bot and select the batch conversation from its history. The earlier messages should be visible.
4. Send the next update without repeating the code or previous balance:

   > Five more available items shipped today. What is the batch code and how many items are still available?

   Check the reply against the record. It should identify **P-17** and **37 items**. Start a separate conversation for the next batch so its updates stay together.

## Optional: Choose a different model

In Olares application settings, edit the following values for OpenMausBot. Changing the application's model ID leaves the shared Router route intact.

| Field | Default | When to change it |
| --- | --- | --- |
| `MODEL_ID` | `default-chat` | To choose another Router model, enter its full Router ID or alias. For a direct endpoint, use the exact ID advertised by that service. |
| `MODEL_ENTRANCE` | Leave blank for the shared Router | To use another OpenAI-compatible service in the same Olares domain, enter the first part of its hostname. For `https://abc123.alice.olares.com`, enter `abc123`. |
| `MODEL_KEY` | Leave blank | Enter a bearer key only for a direct HTTPS entrance that requires one. An endpoint that redirects to a browser sign-in page cannot serve these requests. |
