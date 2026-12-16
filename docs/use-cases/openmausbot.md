---
outline: [2, 3]
description: Create writing and translation assistants with OpenMausBot on Olares, reuse instructions across conversations, and choose chat models for different tasks.
head:
  - - meta
    - name: keywords
      content: "Olares, OpenMausBot, AI assistants, custom instructions, writing assistant, translation assistant, Olares Router"
app_version: "0.0.8"
doc_version: "1.0"
doc_updated: "2026-12-16"
---

# Create task-specific AI assistants with OpenMausBot

OpenMausBot is an open-source chat app that lets you create multiple bots, each with its own instructions and model settings. For example, you can create a writing assistant that polishes your English and a translation assistant that translates English into Chinese. Switch between them or start a new conversation without entering the same instructions again.

OpenMausBot connects to Olares Router by default.

## Learning objectives

- Install OpenMausBot and pair your browser.
- Create bots with task-specific instructions.
- Reuse bot instructions across separate conversations.
- Choose chat models for individual bots and threads.

## Prerequisites

- Use Olares 1.12.7 or later on an AMD64 (x86-64) node. OpenMausBot is available only for AMD64 in Market.
- [Set a default chat model in Olares Router](./olares-router.md#choose-a-default-system-name) and wait for the **Chat** row to show **Callable**.

:::info Supported features on Olares
The Olares version of OpenMausBot supports text conversations. Local shell commands, command-based MCP tools, and browser control are disabled.
:::

## Install OpenMausBot

1. Open Market and search for "OpenMausBot".
2. Keep the default model settings and install OpenMausBot. Wait for the installation to complete.

New bots use `default-chat`, which tells Router to use its current default chat model.

## Pair your browser

In Launchpad, open OpenMausBot. The first time you connect a browser, you need a temporary pairing code.

:::tip
If the app window in Olares Desktop shows `refused to connect`, click the square icon with an outward arrow next to the close button to open OpenMausBot in a separate browser window.
:::

### Generate a pairing code

You need Olares administrator access to generate a pairing code.

1. Make sure [Olares CLI is installed](../developer/cli-install.md#install-olares-cli-and-agent-skills) on your computer.
2. Use your administrator account to [log in to the Olares instance where OpenMausBot is installed](../developer/cli-install.md#log-in-to-olares).
3. Open [Control Hub](../manual/olares/controlhub/index.md) and click **Namespace** in the sidebar.
4. Search for `openmausbot` and copy the namespace name for the target OpenMausBot instance.
5. Click **Pods** in the sidebar. On the **Pod list** tab, filter by **Running** and search for `openmausbot`.
6. Copy the full name of the running pod in the namespace from step 4.
7. Replace `<namespace>` and `<pod>` with the names you copied. Omit the angle brackets and run the command in a terminal.

   ```bash
   olares-cli cluster pod exec <namespace>/<pod> -c openmausbot -- node /app/dist-server/openmausbot.js pair --label "Browser" --ttl 5m
   ```

8. Copy the pairing code from the command output. It expires after five minutes. Run the command again if you need a new code.

:::info Pairing a member's browser
If you're helping a member, generate the code for their OpenMausBot instance and share it with them. The member can then [connect their browser](#connect-your-browser).
:::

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

## Use your writing assistant

Your writing assistant uses its saved instructions in every thread. Each thread keeps its own conversation history.

### Polish a sentence

Send the following sentence to your writing assistant:

> I am looking forward to hear from you and hope we can have a further discuss about this project.

The assistant should return a revision like the one below and briefly explain the changes.

> I look forward to hearing from you, and I hope we can discuss this project further.

### Continue the same thread

Send a follow-up message in the thread where you polished the sentence. If you need to reopen it, open **Activity** > **Threads** in the bot's details panel and select the original thread.

> Could you make the previous sentence sound more casual, as if I were writing to a colleague I know well?

The assistant can use the earlier message to suggest a more casual version.

> Looking forward to hearing from you! I'd love to chat more about this project.

### Reuse your bot's instructions in a new thread

1. Open the thread selector at the top of the conversation and select **New thread**.
2. Send the following sentence without adding any instructions:

   > She suggested me to apply for this position because I have many experiences in marketing.

The new thread uses the instructions you saved for the bot. You should see a revision like this one, followed by a brief explanation.

> She suggested that I apply for this position because I have extensive experience in marketing.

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

## Use a different chat model (optional)

By default, new bots use `default-chat`, which points to the default chat model in Olares Router.

You can choose a different chat model for a bot or an individual thread. Before switching models, go to **LLM** in Olares Router and check that the target model shows **chat** under **Type** and **Callable** under **Status**.

- **For a bot**: Click the bot's icon at the top of the conversation, open its settings, and select **Model**. Choose a chat model. New threads use the bot's selected model by default.
- **For a thread**: Open the model selector in the upper-right corner of the conversation and choose a chat model. To use the bot's model again, select **Use [bot name]'s model**.

For more information about configuring models, see [Use Olares Router as your AI gateway](./olares-router.md).

## Learn more

- [Use Olares Router as your AI gateway](./olares-router.md) to learn how Router handles model names and authentication.
- [Run local LLMs on Olares](./llm-base-apps.md) to deploy a local chat model.
