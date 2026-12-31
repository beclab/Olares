---
outline: [2, 3]
title: Run OpenClaw on Olares
description: Install OpenClaw on Olares, chat in your browser using Router's default model, and personalize the assistant's name, tone, and replies.
head:
  - - meta
    - name: keywords
      content: Olares, OpenClaw, personal AI assistant, Olares Router, browser chat, personalization, memory
app_version: "3.0.5"
doc_version: "1.0"
doc_updated: "2026-12-31"
---

# Run OpenClaw on Olares

OpenClaw is a personal AI assistant that runs on your Olares device. It can carry out tasks on your behalf, from searching the web and managing files to running commands and automating everyday tasks.

On Olares, OpenClaw uses Router's default chat model, so you can start chatting directly in your browser. You can also connect it to messaging apps such as [Discord](openclaw-integration.md) and extend its capabilities with [skills and plugins](openclaw-skills.md).

:::warning New and legacy versions
This guide covers the new **OpenClaw** (chart 3.x.x). You can check **Chart version** on the app's details page in Market.

- If you use **OpenClaw (Legacy)** (chart 2.x.x), see the [legacy guide](openclaw-legacy/openclaw.md). Earlier versions of the legacy app (chart 1.x.x) may still appear as **OpenClaw**.
- You can install both apps side by side. To use your existing chats and settings in the new app, [migrate your data](openclaw-migration.md).
:::

## Learning objectives

- Set up OpenClaw on Olares.
- Chat with OpenClaw and personalize your assistant.

## Prerequisites

<span id="initialize-openclaw"></span><span id="prepare-a-chat-model"></span>

- Olares 1.12.8 or later.
- A [local model](olares-router.md#use-a-local-model) or [cloud model](olares-router.md#use-a-cloud-model) that supports tool calls and is set as `default-chat` in Router. This guide uses the following local model.

  | Model type | Model | How to get it |
  | :--- | :--- | :--- |
  | Chat | [Glimmer 1.5 NVFP4 (Basalt)](https://www.olares.com/market/app/market.olares/basaltmuseglimmer15nvfp4) | Install from Market |

  For long conversations or tasks that involve large documents, we recommend a context window of at least 64K tokens. You can [check the context length in Router](olares-router.md#check-the-context-length).

  :::tip Default chat model
  If `default-chat` shows **Callable** for your model on Router's **Default models** page, you're ready to install OpenClaw. Otherwise, an administrator can [set the default chat model](olares-router.md#choose-a-default-system-name). Changing the default affects all apps that use it.
  :::

## Install OpenClaw

1. Open Market and search for "OpenClaw".
2. Double-click **OpenClaw** to open its details page. In the **Information** panel, make sure **Chart version** is 3.x.x.
3. Click **Get**, then **Install**. When installation finishes, two shortcuts appear in Launchpad.

   - **OpenClaw** opens the web interface where you can chat with your assistant and work with files.
   - **OpenClaw CLI (SSH)** opens a terminal where you can run commands to configure OpenClaw and troubleshoot issues.

:::tip Run multiple OpenClaw agents
Olares supports app cloning. If you want to run multiple independent AI agents for different tasks, you can clone the OpenClaw app. For more information, see [Clone applications](../manual/olares/market/clone-apps.md).
:::

## Chat with OpenClaw

<span id="start-your-first-conversation"></span>

OpenClaw automatically connects to the Gateway using your Olares account. You don't need to enter a Gateway token or manually approve device pairing.

1. Open **OpenClaw** from Launchpad.
2. Wait until the connection status shows **Connected**. The chat interface opens automatically.
3. Say hello or ask a question to get started. Here's an example.

   ```text
   Hi! What can you help me with?
   ```

## Personalize OpenClaw

During your first chat, OpenClaw may ask what you want to call it. You can establish rules, personality traits, and preferences.

1. In the same chat, tell OpenClaw what to call you and how you'd like it to respond. Here's an example.

   ```text
   - Call me Bella. I like simple language without technical jargon and
   concise bulleted answers.
   - You are John, a witty assistant who uses emojis.
   - Never access my calendar without asking first, and never execute any
   financial operations.
   ```

2. Answer any follow-up questions. In OpenClaw's reply, click **Changed files** to see which persona files it updated, such as `IDENTITY.md`, `USER.md`, and `SOUL.md`.
3. (Optional) If the agent fails to update the persona files, explicitly instruct it to do so in the chat.
4. Open Files from Launchpad and go to **Data** > **openclaw** > **agent** > **live** > **workspace**.
5. Check the modified time of the `.md` files to identify which ones were recently updated. Double-click a file to verify that it contains your preferences.

:::tip Modify persona settings
To change these settings in the future, use one of the following methods:

- Ask the agent in the chat to update its rules.
- Download the `.md` files from this folder, edit them in a text editor, and re-upload them to overwrite the old ones.
:::

## Next steps

- [Connect OpenClaw to Discord](openclaw-integration.md) to chat with your assistant remotely.
- [Work with files](openclaw-files.md) to analyze uploaded files or files already stored on Olares.
- [Authorize OpenClaw](openclaw-olares-skills.md) to manage your Olares device from chat.
- [Enable web search](openclaw-web-access.md) to find up-to-date information and check the sources.
- [Manage skills and plugins](openclaw-skills.md) to teach OpenClaw new tasks and connect it to other services.

## Learn more

- [Connect OpenClaw to a messaging app](https://docs.openclaw.ai/channels)
- [Use skills to teach OpenClaw new tasks](https://docs.openclaw.ai/tools/skills)
