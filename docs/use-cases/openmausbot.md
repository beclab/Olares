---
outline: [2, 3]
description: Create an English writing assistant with OpenMausBot on Olares, reuse its instructions across conversations, and choose a chat model.
head:
  - - meta
    - name: keywords
      content: "Olares, OpenMausBot, AI writing assistant, English writing, custom instructions, Olares Router"
app_version: "0.0.7"
doc_version: "1.0"
doc_updated: "2026-12-14"
---

# Create an English writing assistant with OpenMausBot

OpenMausBot is an open-source chat app that lets you give each bot its own instructions. Set up a bot to polish your English and explain its edits, then use it for different writing tasks. On Olares, OpenMausBot connects to Olares Router by default and can use the local and cloud chat models you’ve configured there.

## Learning objectives

- Install OpenMausBot and pair your browser.
- Create a writing assistant and reuse its instructions across conversations.
- Switch models for a conversation or set a default model for OpenMausBot.

## Before you begin

- Use Olares 1.12.7 or later on an AMD64 node. This guide covers OpenMausBot chart 0.0.7, which packages OpenMausBot 0.1.200.
- [Set a default chat model in Olares Router](./olares-router.md#choose-a-default-system-name) and wait for its status to show **Callable**.

The Olares package supports text chat. Local shell commands, command-based MCP tools, and browser control are disabled.

## Install OpenMausBot

1. Open Market and search for `OpenMausBot`.
2. Install OpenMausBot and wait for installation to complete.

## Pair your browser

Open OpenMausBot from Launchpad. In the upper-right corner of the app window, click the square icon with an outward arrow next to the close button. The pairing page opens in a separate browser window. Use the same icon if the app window in Olares Desktop shows `refused to connect`.

If your administrator has already given you a pairing code, go to [Connect your browser](#connect-your-browser).

### Generate a pairing code

You need administrator access to generate a pairing code. [Install Olares CLI](../developer/cli-install.md#install-olares-cli-and-agent-skills) and [log in to the Olares instance where OpenMausBot is installed](../developer/cli-install.md#log-in-to-olares).

1. Open [Control Hub](../manual/olares/controlhub/index.md), click **Namespace** in the sidebar, and search for `openmausbot`. Copy the namespace name for your instance.
2. In the sidebar, click **Pods**. On the **Pod list** tab, filter by **Running**, search for `openmausbot`, and copy the full pod name for that instance.
3. Replace `<namespace>` and `<pod>` with the names you copied, omit the angle brackets, and run the command in a terminal.

   ```bash
   olares-cli cluster pod exec <namespace>/<pod> -c openmausbot -- node /app/dist-server/openmausbot.js pair --label "Browser" --ttl 5m
   ```

4. Copy the pairing code. It expires after five minutes. Run the command again if you need a new code.

### Connect your browser

On the OpenMausBot pairing page in the separate browser window, enter the pairing code and a recognizable device name, then click **Connect**. When the chat workspace opens, you can create your first bot.

## Create a writing assistant

1. Click the **+** at the top of the left sidebar to create a bot.
2. Click the bot’s icon at the top of the conversation to open its details panel. In the panel, click the settings icon and select **Instructions**.
3. Enter the instructions below, set **Job** to `English Writing Assistant`, and click **Done**.

   > You are my English writing assistant. Polish my writing while keeping my meaning and tone. Give me the revised text first, then briefly explain the main changes. Use natural English that suits the intended audience.

## Use your assistant across conversations

### Polish a sentence

Send this sentence to your writing assistant.

> I am looking forward to hear from you and hope we can have a further discuss about this project.

The assistant should give you a revised sentence followed by a short explanation. Its revision might read:

> I look forward to hearing from you, and I hope we can discuss this project further.

### Continue an earlier thread

1. Select your writing assistant in the sidebar. Click its icon at the top of the conversation, then go to **Activity** > **Threads** and select the earlier conversation.
2. Send this follow-up:

   > Could you make the previous sentence sound more casual, as if I were writing to a colleague I know well?

### Start a new thread

1. In the bot’s details panel, under **Activity**, click the **+** next to **Threads**.
2. Send this sentence on its own.

   > She suggested me to apply for this position because I have many experiences in marketing.

Each thread keeps its own conversation history and uses the instructions saved for the bot. In the new thread, the assistant should still give you a revised sentence and explain the main changes.

## Configure chat models

OpenMausBot uses `default-chat` with its built-in Router connection. Choose where to change the model based on what you want the change to affect.

| What you want to change | Where to make the change | Scope |
| --- | --- | --- |
| The model for the open conversation | The model selector in OpenMausBot | The current conversation |
| The default model for OpenMausBot | `MODEL_ID` in the OpenMausBot application settings | This OpenMausBot installation |
| The model behind `default-chat` | **Default models** in Olares Router | Apps that call `default-chat` through Router |

### Switch models in a conversation

In the upper-right corner of the conversation, open the model selector and choose a chat model. With the new model selected, send a test message.

### Set the default model for OpenMausBot

1. [Copy the full model name from Router](./olares-router.md#get-connection-details-from-router) or use an alias you’ve configured there.
2. Go to **Settings** > **Applications** > **OpenMausBot** and click **Manage environment variables**. Set `MODEL_ID` to the model name or alias, leave `MODEL_ENTRANCE` and `MODEL_KEY` empty, then click **Confirm** and **Apply**.
3. After the app restarts, reopen OpenMausBot in a separate browser window. Create a test bot, check the model shown in its first conversation, and send a message.

To make OpenMausBot follow Router’s default again, set `MODEL_ID` to `default-chat` and click **Apply**.

### Change the model behind `default-chat`

In Olares Router, [change the default chat model](./olares-router.md#choose-a-default-system-name) and wait for the **Chat** row to show **Callable**. OpenMausBot requests sent to Router as `default-chat` will use the newly selected model.

### Connect to another model endpoint

To use another OpenAI-compatible service within your Olares domain, get the exact model ID from the target service and find its API entrance in the target app’s settings. Use an API entrance that accepts requests directly. If the entrance redirects to a browser sign-in page, OpenMausBot can’t use it as a model endpoint.

In OpenMausBot’s [application environment variables](../manual/olares/settings/manage-app-env.md#edit-an-application-specific-variable), set the following values.

| Field | Value |
| --- | --- |
| `MODEL_ID` | The exact model ID shown by the target service. |
| `MODEL_ENTRANCE` | The first part of the entrance hostname. For `https://abc123.alice.olares.com`, enter `abc123`. |
| `MODEL_KEY` | The API key if the entrance requires bearer authentication. Otherwise, leave it empty. |

Confirm the changes and click **Apply**. After the app restarts, reopen OpenMausBot in a separate browser window and send a test message with the configured model.

## Learn more

- [Use Olares Router as your AI gateway](./olares-router.md) to configure local and cloud models.
- [Run local LLMs on Olares](./llm-base-apps.md) to deploy a local chat model.
