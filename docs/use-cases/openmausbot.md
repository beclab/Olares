---
outline: [2, 3]
description: Create writing and translation assistants with OpenMausBot on Olares, reuse instructions across conversations, and choose chat models for different tasks.
head:
  - - meta
    - name: keywords
      content: "Olares, OpenMausBot, AI assistants, custom instructions, writing assistant, translation assistant, Olares Router"
app_version: "0.0.8"
doc_version: "1.0"
doc_updated: "2026-12-15"
---

# Create task-specific AI assistants with OpenMausBot

OpenMausBot is an open-source chat app that lets you create multiple bots, each with its own instructions and model settings. For example, you can create a writing assistant that polishes your English and a translation assistant that translates English into Chinese. Switch between them or start a new conversation without entering the same instructions again.

On Olares, OpenMausBot connects to Olares Router by default and can use the local and cloud chat models configured there.

## Learning objectives

- Install OpenMausBot and pair your browser.
- Create bots with task-specific instructions.
- Reuse bot instructions across separate conversations.
- Configure chat models for individual bots, threads, or the application.

## Prerequisites

- Use Olares 1.12.7 or later on an AMD64 (x86-64) node. OpenMausBot is available only for AMD64 in Market.
- [Set a default chat model in Olares Router](./olares-router.md#choose-a-default-system-name) and wait for the **Chat** row to show **Callable**.

:::info Supported features on Olares
The Olares version of OpenMausBot supports text conversations. Local shell commands, command-based MCP tools, and browser control are disabled.
:::

## Install OpenMausBot

1. Open Market and search for "OpenMausBot".
2. Install OpenMausBot and wait for the installation to complete.

## Pair your browser

Open OpenMausBot from Launchpad. The first time you connect your browser, you need a temporary pairing code.

:::tip
If the app window in Olares Desktop shows `refused to connect`, click the square icon with an outward arrow next to the close button to open OpenMausBot in a separate browser window.
:::

Generating a pairing code requires Olares administrator access. You can obtain a valid pairing code from an administrator.

If you already have a pairing code, skip to [Connect your browser](#connect-your-browser).

### Generate a pairing code

[Install Olares CLI](../developer/cli-install.md#install-olares-cli-and-agent-skills) and [log in to the Olares instance where OpenMausBot is installed](../developer/cli-install.md#log-in-to-olares).

1. Open [Control Hub](../manual/olares/controlhub/index.md) and click **Namespace** in the sidebar.
2. Search for `openmausbot` and copy the namespace name for your instance.
3. Click **Pods** in the sidebar. On the **Pod list** tab, filter by **Running** and search for `openmausbot`.
4. Copy the full pod name for your instance.
5. Replace `<namespace>` and `<pod>` with the names you copied, omit the angle brackets, and run the following command in a terminal:

   ```bash
   olares-cli cluster pod exec <namespace>/<pod> -c openmausbot -- node /app/dist-server/openmausbot.js pair --label "Browser" --ttl 5m
   ```

6. Copy the pairing code from the command output.

The pairing code expires after five minutes. Run the command again if you need a new code.

### Connect your browser

1. On the OpenMausBot pairing page, enter the pairing code and a recognizable device name.
2. Click **Connect**.

When the chat workspace opens, you can create your first bot.

## Create a bot with custom instructions

Create an English writing assistant that polishes your writing and explains its changes.

1. Click the **+** at the top of the left sidebar to create a bot.
2. Click the bot's icon at the top of the conversation to open its details panel. Click the settings icon at the top of the panel and select **Instructions**.
3. Enter the following instructions:

   ```text
   You are my English writing assistant. Polish my writing while keeping my meaning and tone. Give me the revised text first, then briefly explain the main changes. Use natural English that suits the intended audience.
   ```

4. Set **Job** to `English Writing Assistant` and click **Done**.

## Reuse bot instructions across conversations

Each bot can have multiple conversation threads. Each thread has its own conversation history and uses the instructions saved for the bot.

### Polish a sentence

Send the following sentence to your writing assistant:

> I am looking forward to hear from you and hope we can have a further discuss about this project.

The assistant should return a revised sentence followed by a brief explanation. For example:

> I look forward to hearing from you, and I hope we can discuss this project further.

### Continue an earlier thread

1. Open the thread selector at the top of the conversation and select the earlier thread.
2. Send the following message:

   > Could you make the previous sentence sound more casual, as if I were writing to a colleague I know well?

The assistant can use the earlier conversation to adjust the tone. For example:

> Looking forward to hearing from you! I'd love to chat more about this project.

### Start a new thread

1. Open the thread selector at the top of the conversation and select **New thread**.
2. Send the following sentence without adding any instructions:

   > She suggested me to apply for this position because I have many experiences in marketing.

The assistant should still polish the sentence and explain its changes. For example:

> She suggested that I apply for this position because I have extensive experience in marketing.

You can also switch between threads or start a new one under **Activity** > **Threads** in the bot's details panel.

## Create a second bot for a different task

Create a translation assistant to translate English into Chinese while keeping your writing assistant's instructions unchanged.

1. Click the **+** at the top of the left sidebar to create another bot.
2. Open the bot's **Instructions** and enter the following:

   ```text
   Translate English text into natural Chinese while preserving the original meaning and tone. Return only the translation, without explanations.
   ```

3. Set **Job** to `English-to-Chinese Translator` and click **Done**.
4. Send the same sentence you used in the new thread with your writing assistant:

   > She suggested me to apply for this position because I have many experiences in marketing.

The translation assistant should return only the Chinese translation. For example:

> 她建议我申请这个职位，因为我有丰富的市场营销经验。

You can now switch between the two bots in the left sidebar. Each bot retains its own instructions, so you can switch between writing and translation tasks without reconfiguring either bot.

## Configure chat models

By default, OpenMausBot connects to Olares Router and uses `default-chat`. You can choose different models for individual bots or threads, or change the initial model for newly created bots.

| Level | Where to configure it | What it controls |
| --- | --- | --- |
| Router | **Default models** in Olares Router | The model behind `default-chat` for applications that use it. |
| Application | `MODEL_ID` in the OpenMausBot application settings | The initial model for newly created bots. |
| Bot | **Bot settings** > **Model** | The default model for new threads in that bot. |
| Thread | The model selector in the conversation | The model used by that thread only. |

### Choose a model for a bot

You can assign different chat models to your writing and translation assistants based on their tasks.

1. Select a bot in the left sidebar and click its icon at the top of the conversation.
2. In the details panel, click the settings icon and select **Model**.
3. Open the model selector and choose a chat model.
4. Start a new thread and send a test message.

New threads use the bot's selected model by default. Changing this setting does not affect other bots or override a model selected independently for an existing thread.

### Choose a model for a thread

1. Open an existing thread or start a new one.
2. Open the model selector in the upper-right corner of the conversation and choose another chat model.
3. Send a message to test the selected model.

This selection applies only to the current thread. Other threads and the bot's model settings remain unchanged.

To return to the bot's model, open the model selector and choose **Use [bot name]'s model**, where `[bot name]` is the name of your bot.

### Set the initial model for new bots

To use a specific Router model as the initial model for new bots, configure `MODEL_ID` in the OpenMausBot application settings. This does not change Router's default chat model.

1. [Copy the full model name from Router](./olares-router.md#get-connection-details-from-router) or use an alias configured there.
2. Go to **Settings** > **Applications** > **OpenMausBot** and click **Manage environment variables**.
3. Set `MODEL_ID` to the model name or alias. Leave `MODEL_ENTRANCE` and `MODEL_KEY` empty.
4. Click **Confirm** and then **Apply**.
5. After the app restarts, reopen OpenMausBot.
6. Create a bot, check its initial model in the conversation, and send a test message.

To make new bots use Router's default chat model again, set `MODEL_ID` to `default-chat` and apply the change.

### Change the model behind default-chat

To change the model used by applications that rely on `default-chat`, [change the default chat model in Olares Router](./olares-router.md#choose-a-default-system-name) and wait for the **Chat** row to show **Callable**.

OpenMausBot requests sent to Router as `default-chat` will use the newly selected model.

### Connect to another model endpoint

You can connect OpenMausBot directly to another OpenAI-compatible model service within your Olares domain over HTTPS.

Get the exact model ID from the target service and find its API entrance in the target app's settings. The entrance must accept API requests directly without redirecting to a browser sign-in page.

1. Open OpenMausBot's [application environment variables](../manual/olares/settings/manage-app-env.md#edit-an-application-specific-variable).
2. Configure the following values:

   | Field | Value |
   | --- | --- |
   | `MODEL_ID` | The exact model ID provided by the target service. |
   | `MODEL_ENTRANCE` | The first part of the entrance hostname. For `https://abc123.alice.olares.com`, enter `abc123`. |
   | `MODEL_KEY` | The API key if the entrance requires bearer authentication. Otherwise, leave it empty. |

3. Click **Confirm** and then **Apply**.
4. After the app restarts, reopen OpenMausBot.
5. Create a test bot and send a message using the configured model.

## Learn more

- [Use Olares Router as your AI gateway](./olares-router.md) to configure local and cloud models.
- [Run local LLMs on Olares](./llm-base-apps.md) to deploy a local chat model.
