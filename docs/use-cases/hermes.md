---
outline: [2, 3]
description: Install Hermes Agent on Olares, chat in your browser, in the terminal, or on Discord, delegate tasks to subagents, create reusable skills, and connect other apps through the Gateway API.
head:
  - - meta
    - name: keywords
      content: Olares, Hermes Agent, Glimmer, Router, skills, subagents, Discord, Gateway API, Open WebUI
app_version: "3.0.0"
doc_version: "1.0"
doc_updated: "2026-12-25"
---

# Run Hermes Agent on Olares

Hermes Agent is an AI assistant from Nous Research that turns your instructions into actions, from running commands and analyzing files to delegating work to subagents and saving reusable skills.

On Olares, Hermes Agent uses Router's default chat model, so you can chat in your browser without a model API key. You can also manage Olares from chat with built-in Olares skills, or connect other apps through the OpenAI-compatible Gateway API.

:::warning New and legacy versions
This guide covers the new **Hermes Agent** (chart 3.x.x). You can check **Chart version** on the app's details page in Market.

- If you use **Hermes Agent (Legacy)** (chart 2.x.x), see the [legacy guide](hermes-legacy.md). Earlier versions of the legacy app (chart 1.x.x) may still appear as **Hermes Agent**.
- To move your data from the legacy app to Hermes Agent, see the [migration guide](hermes-migration.md).
:::

## Learning objectives

- Install Hermes Agent on Olares.
- Chat with Hermes in your browser, in the terminal, or through a Discord bot.
- Track the work Hermes delegates to subagents and review their findings.
- Save a recurring task as a skill and reuse it in a new chat.
- Connect Hermes Agent to other applications such as Open WebUI.

## Prerequisites

<span id="configure-hermes-agent"></span>
<span id="step-2-run-the-setup-wizard"></span>

To start your first chat, you need the following.

- Olares 1.12.8 or later.
- A chat model with a context window of at least 64K tokens. Set it as `default-chat` in [Router](olares-router.md#choose-a-default-system-name). This guide uses the following local model.

  | Model type | Model | How to get it |
  | :--- | :--- | :--- |
  | Chat | [Glimmer 1.5 NVFP4 (Basalt)](https://www.olares.com/market/app/market.olares/basaltmuseglimmer15nvfp4) | Install from Market |

  :::tip Default chat model
  Hermes can use any compatible model that shows **Callable** for `default-chat` on Router's **Default models** page. Changing this default affects all apps that use it.
  :::

## Install Hermes Agent

1. Open Market and search for "Hermes Agent".
2. Select **Hermes Agent** with chart 3.x.x.
3. Click **Get**, then **Install**, and wait for installation to finish.

## Interact with Hermes Agent

Choose how you want to chat with Hermes. You can start in your browser right away, use the terminal if you prefer the command line, or connect a Discord bot for remote access.

### Option 1: Browser chat

In your first chat, you can check that Hermes responds using the model you set up in Router.

1. Open **Hermes Agent** from Launchpad.
2. In **Chats**, click **New chat**.
3. In the message box at the bottom, leave **Default Chat** selected. This uses the model assigned to `default-chat` in Router.
4. Say hello to Hermes or ask a question to get started.

   ![Hermes Agent showing New chat in the sidebar, a reply to Hello, and Default Chat in the message box](/images/manual/use-cases/hermes-first-chat.jpg#bordered)

<span id="option-1-terminal-chat"></span>

### Option 2: Terminal chat

If you prefer terminal chat, you can use the Hermes Terminal User Interface (TUI) without any extra setup.

1. In a chat, expand the right sidebar, click **+**, and select **Terminal**.
2. Type `hermes` and press **Enter** to launch the TUI in the same terminal window.
3. Type a message and press **Enter** to send it. For example, ask Hermes to check the available disk space.

   > Is there enough free space in your sandbox to process a 2 GB file?

   ![Hermes Agent with a browser chat in the center and the disk space question in the Terminal panel on the right](/images/manual/use-cases/hermes-terminal-chat.jpg#bordered)

4. To close the TUI and return to the command line, type `/exit` and press **Enter**.

:::details Resume a previous conversation
You can find your terminal conversations in **Chats**. Click **Search chats**, enter a keyword from the conversation, and select the conversation from the results.

To continue a conversation in the terminal, run `hermes sessions list` to find its session ID, then run the following command. Replace `SESSION_ID` with the ID of the conversation.

```bash
hermes chat --resume SESSION_ID
```
:::

### Option 3: Remote chat via Discord

To chat with your agent remotely, connect it to a Discord bot. You need a Discord account and permission to add a bot to a server.

#### Step 1: Create a Discord bot

1. Log in to the [Discord Developer Portal](https://discord.com/developers/home) with your Discord account.
2. Select **Applications** from the left sidebar, and then click **New Application**.

    ![New application in Discord developer portal](/images/manual/use-cases/hermes-new-app.png#bordered)

3. Enter a name for the new app, agree to the terms, and then click **Create**.

    ![Create an application window](/images/manual/use-cases/hermes-create-app.png#bordered){width=40%}

4. From the left sidebar, select **Bot**.
5. Scroll down to the **Privileged Gateway Intents** section and enable the following settings:

    - Presence Intent
    - Server Members Intent
    - Message Content Intent

    ![Privileged gateway intents](/images/manual/use-cases/hermes-privileged-gateway-intents.png#bordered)

6. Click **Save Changes**.
7. Scroll up to the **Token** section, click **Reset Token**, and then copy the generated token for your Discord bot. You'll use this token in Step 3.

    ![Reset token](/images/manual/use-cases/hermes-reset-token.jpg#bordered)

#### Step 2: Invite the bot to your server

1. From the left sidebar, select **OAuth2**, and then find the **OAuth2 URL Generator** section:

    a. In **Scopes**, select **Bot** and **applications.commands**.

    ![OAuth2 URL Generator](/images/manual/use-cases/hermes-oauth21.jpg#bordered)

    b. Scroll down to **Bot Permissions**, set the permissions as shown in the following image. You can modify the settings later.

    ![Bot permissions](/images/manual/use-cases/hermes-bot-permissions.jpg#bordered)

2. Copy the **Generated URL** at the bottom.
3. Paste the URL into a new browser tab, select your Discord server from **Add to server**, click **Continue**, and then click **Authorize**.

    ![Add Discord bot to server](/images/manual/use-cases/hermes-add-bot.png#bordered){width=50%}

    The bot is authorized and added to your server.

    ![Bot added to server](/images/manual/use-cases/hermes-bot-added.png#bordered)

#### Step 3: Configure the messaging platform

Use the Hermes gateway to connect your bot to Hermes Agent and choose who can chat with it.

1. In a Hermes chat, expand the right sidebar, click **+**, and select **Terminal**. Run the following command to start the configuration wizard.

   ```bash
   hermes gateway setup
   ```

2. Select **Discord** as your messaging platform.
3. Follow the prompts to configure the bot integration.

   - **Discord bot token**: Paste the token generated in Step 1.
   - **Allow yourself**: Verify your Discord account and press **Enter** to accept. Leave **Other allowed users** blank.
   - (Optional) **Home channel ID**: Enter the ID of the Discord channel where you want Hermes to send scheduled task results and notifications.

4. Select **Done**.
5. If prompted to **Restart the gateway to pick up changes**, enter `y`. The gateway restart disconnects the web terminal. Wait for Hermes to show **Connected**.

#### Step 4: Chat with Hermes Agent in Discord

Once the bot is online, you can chat with Hermes Agent directly in Discord.

1. In Discord, find the bot in your server's member list. A green status icon means the bot is online.
2. Open the bot's profile and send a message. If you are talking to it in a channel, mention it first.

## Complete complex tasks with subagents

When a task has several independent parts, Hermes can have subagents work on them in parallel and combine their findings in one response. Hermes decides when to use subagents, or you can specify which parts to delegate.

In this example, you'll ask Hermes to compare three Italian cities and recommend one for a family trip.

1. In the Hermes Agent browser window, go to **Chats** and click **New chat**.
2. Send the following request.

   ```text
   My family has three days in Italy this October. We can visit just one city.
   Should we pick Rome, Florence, or Venice? We love art and local food but prefer short walks.

   Research each city independently. For each one, put together a three-day itinerary
   with a convenient place to stay, travel times between sights, and admission costs.
   Check opening days and prices on official websites and include links.
   Then compare the three plans and recommend the best fit for us.
   ```

3. If Hermes delegates the research, click the subagent count above the message box. In this example, **3 Subagents** expands to show a separate task for each city.

   ![Three subagents researching Rome, Florence, and Venice in the expanded task list above the message box](/images/manual/use-cases/hermes-subagents-italy.png#bordered)

4. Review the comparison and recommendation in the chat. To read the individual reports, expand **Subagent Tasks Completed**.

## Create and reuse a skill

If you often repeat a task, you can save the steps and your preferences as a skill. In a new chat, Hermes can recognize a similar request and load the skill automatically. You can also ask Hermes to use it by name.

In the [previous example](#complete-complex-tasks-with-subagents), Hermes compared three cities in Italy. Now you'll save that workflow and use it to plan a trip to Spain without repeating your preferences.

1. In the same chat, ask Hermes to save the workflow and your travel preferences.

   ```text
   Save this travel planning workflow as a skill called family-trip-planner.
   Keep our preferences for art, local food, and short walks.
   Use it to compare destinations and recommend a suitable itinerary
   for future family trips.
   ```

2. When Hermes confirms that it saved the skill, click **New chat**.
3. Ask Hermes to help you choose a destination for another trip.

   ```text
   We're planning a four-day family trip to Spain.
   Should we visit Madrid, Barcelona, or Seville?
   ```

4. To check whether Hermes used the skill, expand **Worked for** above the first reply and look for **Loaded skill: family-trip-planner**.

   ![Hermes loads family-trip-planner in a new chat about Spain and applies the preferences for art, local food, and short walks](/images/manual/use-cases/hermes-reuse-skill.png#bordered)

5. Review the recommendation and see how Hermes applied your saved preferences.

### Install skills and enable plugins in Terminal

In **Terminal**, run `hermes skills list` to check which skills are installed. To find another skill, replace `TOPIC` with a search term and `SKILL_ID` with an ID from the results. Review the skill before installing it.

```bash
hermes skills search TOPIC
hermes skills inspect SKILL_ID
hermes skills install SKILL_ID
```

On a fresh installation, Google Gemini, Hermes Mobile, QQ Bot and Weixin are disabled by default. To use QQ Bot, run `hermes plugins install qqbot --enable`, then check `hermes plugins list`. You still need to configure the bot account.

:::details Check the model and sandbox settings
Run `hermes config get model.default` and `hermes config get terminal.backend`. The defaults are `default-chat` and `ssh`. Keep `ssh` so the assistant runs commands in the sandbox. To check Homebrew there, ask the assistant to run `brew --version`. The web terminal runs in a separate environment.

Use `hermes config path` to locate the configuration file and `hermes config check` to validate it. Back it up before running `hermes config edit`.
:::

## Connect Hermes Agent to other applications

Hermes Agent provides an OpenAI-compatible Gateway API so you can chat with Hermes from other applications.

This example shows how to add Hermes to the model list in Open WebUI 0.14.2. You need administrator access to Open WebUI on the same Olares device as Hermes Agent.

### Step 1. Enable the Gateway API

The Gateway API is off by default. You'll use the same key here and in Open WebUI.

1. Use a password manager to generate and save a random key of 64 hexadecimal characters (0–9, a–f, or A–F).
2. In Olares Settings, go to **Applications** > **Hermes Agent** > **Manage environment variables**.
3. Click <i class="material-symbols-outlined">edit_square</i> next to `GATEWAY_CHAT_KEY`, paste the key, and click **Confirm**.
4. Click <i class="material-symbols-outlined">edit_square</i> next to `API_SERVER_ENABLED`, select `true` from the drop-down list, and click **Confirm**.
5. Click **Apply** and wait for Hermes Agent to restart.

:::details Disable the Gateway API
1. In Olares Settings, go to **Applications** > **Hermes Agent** > **Manage environment variables**.
2. Set `API_SERVER_ENABLED` to `false` and click **Confirm**.
3. Click **Apply**.
:::

### Step 2. Get the Gateway API URL

1. In Olares Settings, go to **Applications** > **Hermes Agent**.
2. Under **Entrances**, click **Hermes Gateway API**.
3. Under **Endpoint settings**, copy the **Endpoint** URL.

### Step 3. Connect Open WebUI

Add the Gateway API URL and key to Open WebUI so it can find Hermes and send it your messages.

:::warning
Anyone who can use this connection in Open WebUI can ask Hermes to run tools. If you've signed in to Olares CLI, those tools can use your Olares account's permissions.
:::

1. In Open WebUI, click your profile icon and select **Settings**.
2. Under **Admin**, go to **AI** > **Connections**.
3. Click <i class="material-symbols-outlined">add</i> (**Add Connection**) to the right of the search box and select **OpenAI-Compatible (Chat Completions)**.
4. In the **Add Connection** dialog, configure the following fields.
   - **API Base URL**: Paste the **Endpoint** URL you copied in Step 2 and append `/v1`. For example, `https://baf3d7172.olaresdemo.olares.com/v1`.
   - **Auth**: Leave **Bearer** selected. In the **API Key** field next to it, paste the key you saved in Step 1.
   - **API Type**: Leave **Chat Completions** selected.
5. Click <i class="material-symbols-outlined">refresh</i> (**Verify Connection**) next to the URL.
6. When you see **Server connection verified**, click **Save** in the dialog.
7. Back on the **Connections** page, click **Save** again.
8. Click **Back** to return to the chat screen and make sure **hermes-agent** is selected in the model list. You can start chatting with it now.

:::details OpenAI: Network Problem
Check these settings, then click **Verify Connection** again.

- In Olares Settings, make sure `API_SERVER_ENABLED` is set to `true` for Hermes Agent as described in [Step 1](#step-1-enable-the-gateway-api).
- In Open WebUI, make sure **API Base URL** is the [Hermes Gateway API endpoint](#step-2-get-the-gateway-api-url) followed by `/v1`.
- Set **Auth** to **Bearer** and make sure **API Key** matches `GATEWAY_CHAT_KEY` exactly.

If you see `401 Authorization Required` in a chat reply, check the API key. If you see `404 Not Found`, check the URL and make sure the Gateway API is enabled.
:::

## Next steps

- <span id="work-with-files-in-hermes-agent"></span><span id="upload-a-file-to-hermes-agent"></span><span id="access-local-files-on-olares"></span>[Work with files](hermes-files.md) to analyze uploaded files or files already stored on Olares.
- <span id="manage-olares-with-hermes-agent"></span>[Manage Olares with Hermes Agent](hermes-olares-skills.md) to check app status and resource usage from chat.
- <span id="manage-lan-computers-over-ssh"></span>[Manage LAN computers over SSH](hermes-ssh.md) to run commands on other computers on your local network.
- <span id="faqs"></span><span id="why-isn-t-hermes-replying-in-a-new-chat"></span><span id="why-does-the-web-terminal-return-a-503-error"></span><span id="how-do-i-restart-the-hermes-gateway"></span><span id="what-if-i-receive-a-pairing-code-in-discord"></span><span id="why-is-the-gateway-api-unavailable-after-i-set-the-api-key"></span>[Troubleshoot common issues](hermes-common-issues.md) when using Hermes Agent on Olares.

## Learn more

- [CLI Interface](https://hermes-agent.nousresearch.com/docs/user-guide/cli): Explore advanced terminal commands.
- [Messaging Platforms](https://hermes-agent.nousresearch.com/docs/user-guide/messaging/): Connect Hermes to Slack, Telegram, and other platforms.
- [Skills System](https://hermes-agent.nousresearch.com/docs/user-guide/features/skills): Install and manage skills.
- [Tools & Toolsets](https://hermes-agent.nousresearch.com/docs/user-guide/features/tools): Choose which tools Hermes can use.
- [Create a server in Discord](https://support.discord.com/hc/en-us/articles/204849977-How-do-I-create-a-server): Set up a server for your bot.
- [Find Discord IDs](https://support.discord.com/hc/en-us/articles/206346498-Where-can-I-find-my-User-Server-Message-ID): Find your Discord user, server, and channel IDs.
