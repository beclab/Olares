---
noindex: true
search: false
prev: false
next:
  text: Manage LAN computers with Hermes Agent (Legacy) over SSH
  link: /use-cases/hermes-ssh-1.12.7
outline: [2, 3]
description: Set up Hermes Agent (Legacy) on Olares, connect a local model, chat in Hermes CLI or Hermes Webapp, and manage files and apps with Olares skills.
head:
  - - meta
    - name: keywords
      content: Olares, Hermes, Hermes Agent, Webapp, delegation, local models, Discord bot, self-hosted
app_version: "2.0.5"
doc_version: "3.6"
doc_updated: "2026-12-30"
---

# Set up Hermes Agent (Legacy) on Olares

Hermes Agent is a self-directed AI assistant that connects to your local models to execute system tasks, generate code, and manage workflows. It retains memory across sessions and creates reusable skills based on your interactions.

In Olares, you can use the built-in skills that allow your agent to manage your device's files and applications. You can also interact with your agent remotely via messaging platforms like Discord, or integrate it with other applications like Open WebUI.

:::warning This guide covers the legacy app
In Market, the legacy app appears as **Hermes Agent (Legacy)** (chart 2.x.x). Earlier versions of the legacy app (chart 1.x.x) may still appear as **Hermes Agent**.

If you used an early 2.x test build, back up your test profile before updating. The update does not restore that profile to the original data directory.

To accommodate breaking changes in Hermes Agent 1.0, Olares redesigned how it deploys Hermes Agent. You can't upgrade the legacy app in place.

You can [install the new Hermes Agent](hermes.md#install-hermes-agent) (chart 3.x.x) alongside the legacy app and [migrate your data](hermes-migration.md) when you're ready.
:::

## Learning objectives

In this guide, you will learn how to:
- Install Hermes Agent on Olares.
- Configure Hermes Agent to connect to a local model.
- Chat with your agent through Hermes CLI or Hermes Webapp.
- Delegate a task to a subagent and read its result.
- Integrate with Discord for remote chat.
- Use Olares skills to manage files and applications via the agent.
- Enable the Gateway API to connect Hermes Agent with other applications like Open WebUI.

## Prerequisites

Before you begin, you need:

- Discord account: Required to create the bot application.
- Discord server: A server where you have permissions to add bots.
- The following model:

    | Model type | Model | How to get it |
    | :--- | :--- | :--- |
    | Chat | [Glimmer 1.5 NVFP4 (Basalt)](https://www.olares.com/market/app/market.olares/basaltmuseglimmer15nvfp4) | Install from Market |

    :::tip
    Hermes Agent requires a model with a context window of at least 64K tokens.
    :::

## Install Hermes Agent

1. Open Market and search for "Hermes Agent". Select **Hermes Agent (Legacy)**.

   ![Install Hermes Agent](/images/manual/use-cases/hermes-agent.png#bordered)

2. Click **Get**, then **Install**, and wait for installation to complete.

Hermes Webapp and the bundled delegation plugin require chart 1.3.51 (Hermes Agent 0.22.7) or later. You can check **Chart version** on the app's detail page in Market.

After installation, you'll see three shortcuts in Launchpad:

| Shortcut | Use it to |
| --- | --- |
| Hermes CLI | Run initial setup, enter commands, and troubleshoot. |
| Hermes Dashboard | Manage models, skills, messaging channels, and gateway settings. |
| Hermes Webapp | Chat in the browser, continue saved sessions, and follow delegated tasks. |

Complete the model setup below before starting your first conversation in Hermes Webapp.

:::tip Run multiple Hermes agents
Olares supports app cloning. If you want to run multiple independent AI agents for different tasks, you can clone the Hermes Agent app. For more information, see [Clone applications](../manual/olares/market/clone-apps.md).
:::

## Configure Hermes Agent

Run a quick setup to connect Hermes Agent to your local model.

### Step 1: Get model connection details

1. Open Router from Launchpad. On **Default models**, set Glimmer 1.5 NVFP4 (Basalt) as the default chat model and wait until `default-chat` shows **Callable**.
2. <!--@include: ../reusables/ai-service-connections.md#router-openai-base-url-->

3. Open **Settings** > **Applications**, select Glimmer 1.5 NVFP4 (Basalt), and open **Manage environment variables**. Under **ENGINE_ARGS**, read the number after `--max-context`. Enter this token count in the next step. See [Check the engine’s context length](llm-base-apps.md#view-model-details-in-router).

### Step 2: Run the setup wizard

1. Open the Hermes CLI app from the Launchpad.
2. Enter the following command to start the configuration wizard:

   ```bash
   hermes setup
   ```

3. The wizard guides you through a series of steps. Use the arrow keys to navigate and press **Enter** to confirm.

    The model-selection prompts below are alternative branches. Follow the row that matches the number of models detected, then continue to **Context length in tokens**.

    | Settings   | Option   |
    |:-----------|:---------|
    | How would you like to set up Hermes | Select **Full setup — configure every provider, tool & option yourself (bring your own keys)**. |
    | Select provider | Select **Custom endpoint (enter URL manually)**.  |
    | API base URL  | Enter the **Base URL** you copied from Router.  |
    | API key  | Enter `olares`.<br>The input remains hidden for security. |
    | Select API compatibility mode | Enter `1` to select **Auto-detect**. |
    | Use this model? [Y/n] — only when one model is detected | Enter `n`. At the following **Model name** prompt, enter `default-chat`. This confirmation accepts yes/no, not a model name. |
    | Select model [1-N] or type name — only when multiple models are detected | Type `default-chat` instead of selecting a numbered model. |
    | Model name — when no model is detected | Enter `default-chat`. |
    | Context length in tokens | Enter the context size read in the previous step, such as `73728` for `--max-context 73728`. Hermes requires at least `65536` tokens. The value must not exceed the engine configuration. |
    | Display name |  Enter a name to identify this model, such as `router-chat`.|
    | Select terminal backend | Select **Local - run directly on this machine**. |
    | Select platforms to configure | Press **Enter** to skip for now. |
    | Tools for CLI | Press **Enter** to skip for now. |
    | Choose a provider | Select **Skip - keep defaults / configure later**. |
    | Select Search Provider | Select **Skip - keep defaults / configure later**. |

4. Continue through any remaining optional service prompts. Skip services you have not configured. At the usage statistics prompt, select **No thanks** to continue without sharing statistics.
5. Wait until the wizard shows `Ready to go`. Keep the Hermes CLI window open for the next step.

## Interact with Hermes Agent

### Option 1: Terminal chat

The Terminal User Interface (TUI) runs directly in the Hermes CLI with no extra setup. It is ideal for quick tests.

1. When the setup wizard completes, it shows `Ready to go` with the available commands:

    - `hermes`: Start chatting.
    - `hermes gateway`: Start the messaging gateway.
    - `hermes doctor`: Check for issues.

2. Type `hermes` and press **Enter** to launch the TUI.

   :::tip
   If you exited the wizard, manually start the chat by entering `hermes` in the Hermes CLI.
   :::

3. Send a message, such as `what can you do`, to verify that the agent responds correctly.

    ![Hermes TUI chat](/images/manual/use-cases/hermes-tui1.png#bordered)

4. To close the TUI and return to the standard CLI, type `/exit`, and then press **Enter**.

### Option 2: Browser chat with Hermes Webapp

Hermes Webapp provides a browser workspace for the same Hermes Agent installation. It shares the model configuration and saved sessions with the other interfaces.

1. Open the Hermes CLI from the Launchpad. If a chat is running, enter `/exit` to return to the shell.
2. Run the following command to show the generated Webapp login credentials:

   ```bash
   cat /opt/data/webapp/olares-login.txt
   ```

   If you already configured Hermes username/password authentication before upgrading, continue using those credentials. The upgrade preserves them and does not generate a new login file for that account.

3. Open Hermes Webapp from the Launchpad. Enter the username and password, then click **Sign in**. This is a separate login from your Olares account.
4. Click **New session**, enter a message, and send it. For example, ask the agent to help plan a weekly file cleanup. Review its proposed actions before asking it to make changes.

   With the Router setup above, the model selector shows **Default Chat**. The agent uses the model selected for `default-chat` in Router.

5. To continue a conversation later, select it under **Sessions** in the sidebar.

The generated login information and conversations are retained when the app restarts.

:::tip Hermes Webapp is missing from Launchpad
Check that your installation has chart 1.3.51 or later. If you previously disabled Webapp explicitly, the upgrade keeps that setting. To enable it, run `hermes config set webapp.enabled true` followed by `hermes gateway restart` in the Hermes CLI.
:::

### Option 3: Remote chat via Discord

To chat with your agent remotely, connect it to a Discord bot.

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
7. Scroll up to the **Token** section, click **Reset Token**, and then copy the generated token for your Discord bot. You need the token for messaging platform configuration later in the Hermes CLI.

    ![Reset token](/images/manual/use-cases/hermes-reset-token.png#bordered)

#### Step 2: Invite the bot to your server

1. From the left sidebar, select **OAuth2**, and then find the **OAuth2 URL Generator** section:

    a. In **Scopes**, select **Bot** and **applications.commands**.

    ![OAuth2 URL Generator](/images/manual/use-cases/hermes-oauth21.png#bordered)

    b. Scroll down to **Bot Permissions**, set the permissions as shown in the following image. You can modify the settings later.

    ![Bot permissions](/images/manual/use-cases/hermes-bot-permissions.png#bordered)

2. Copy the **Generated URL** at the bottom.
3. Paste the URL into a new browser tab, select your Discord server from **Add to server**, click **Continue**, and then click **Authorize**.

    ![Add Discord bot to server](/images/manual/use-cases/hermes-add-bot.png#bordered){width=50%}

    The bot is authorized and added to your server.

    ![Bot added to server](/images/manual/use-cases/hermes-bot-added.png#bordered)

#### Step 3: Configure the messaging platform

Connect Hermes Agent to your Discord bot by configuring and running the Hermes gateway.

1. Open the Hermes CLI, and then enter the following command to start the configuration wizard:

   ```bash
   hermes gateway setup
   ```

2. Select **Discord** as your messaging platform.
3. Follow the prompts to configure the bot integration:

   - **Discord bot token**: Enter the bot token generated from your Discord Developer Portal. The input remains hidden.
   - **Allowed user IDs or usernames**: Enter your Discord user ID to restrict access to yourself.
   - (Optional) **Home channel ID**: Enter the ID of the Discord channel where the bot operates.

4. Select **Done**.
5. When prompted to **Restart the gateway to pick up changes**, enter `y`.
6. Check your bot status in Discord. A green status icon confirms the bot is online, which means the gateway restarted successfully and the configuration is correct.

#### Step 4: Authorize your account

For security, the bot does not talk to unauthorized users. You must pair your Discord account with the bot.

1. Send a Direct Message to your new bot. The bot will reply with an error message containing a pairing code.
2. Open the Hermes CLI and enter the following command:

    ```bash
    hermes pairing approve discord {Your-Pairing-Code}
    ```

3. Once approved, you can start chatting with your agent in Discord. If you are talking to it in a channel, mention it first.

## Delegate a task to a subagent

A subagent can work on a separate task and return its result to the main conversation. The advanced-delegation plugin adds the `/delegation` command used below.

:::info First-time plugin installation
With chart 1.3.51, Hermes automatically installs the advanced-delegation plugin if it is missing. This installation requires access to GitHub. If you previously disabled this plugin, run `hermes plugins enable advanced-delegation` in the Hermes CLI before starting a new conversation.
:::

1. Start a conversation in Hermes CLI or open **Chat** in Hermes Dashboard.
2. Enter the following command to use the default delegation mode for new sessions:

   ```text
   /delegation default
   ```

3. Enter `/new` to start a session with that setting. In the default mode, a subagent uses your main model unless you configured a separate delegation model.
4. Ask the agent to delegate a small task. For example:

   ```text
   Ask a subagent to check an order total: 137 items at 283 each. Report the total when it finishes.
   ```

   The agent starts the subagent and returns its result to the conversation when the task finishes. You can also follow delegated tasks in Hermes Webapp.

:::details Choose a named model route
To configure separate model routes, run `hermes delegation config` in the Hermes CLI. Configure at least one route before switching to `model_map`. For a route through Router, use the **Apps in Olares** Base URL obtained earlier and `default-chat` as the model name. Use `olares` if a key is required.

In a conversation, `/delegation model_map` saves the mode for the next session. `/delegation model_map --now` also applies it to the current conversation. Switch back with `/delegation default`.

For the route editor and additional options, see the [official advanced-delegation guide](https://hermes-agent.nousresearch.com/marketplace/advanced-delegation).
:::

## Manage Olares with your Hermes Agent

Use the pre-installed Olares CLI skills directly in Hermes Agent to manage files and applications on your Olares device. For example, ask it to list files, read logs, or install apps from Olares Market.

1. Open the Hermes CLI from the Launchpad.
2. Run the following commands one by one to confirm that both `olares-cli` and its skills are properly installed and enabled:

   ```bash
   olares-cli -v
   hermes skills list
   ```

3. Before using the skills, run the following command to log in to your Olares account. Replace {your-olares-id} with your Olares ID (e.g. olaresdemo@olares.com):

   ```bash
   olares-cli profile login --olares-id {your-olares-id}
   ```

4. Follow the prompt to enter your Olares login password. For security, the password is hidden.
5. You can now enter the TUI, and ask the agent to interact with your Olares environment. For example, ask it to install an app from Olares Market.

## Manage LAN computers over SSH

You can also ask Hermes to run commands and scripts on LAN computers over SSH. For key setup, disk-space checks on one or more computers, and connection troubleshooting, see [Manage LAN computers with Hermes Agent over SSH](hermes-ssh-1.12.7.md).

## Integrate Hermes Agent with other applications

Hermes Agent provides an OpenAI-compatible API, allowing you to integrate it with other applications like Open WebUI or Hermes Workspace.

### Step 1: Enable the Gateway API

1. Open Olares Settings, and then go to **Applications** > **Hermes Agent** > **Manage environment variables**.

    ![Hermes Agent environment variables](/images/manual/use-cases/hermes-env-var.png#bordered)

2. Find **API_SERVER_ENABLED**, click <i class="material-symbols-outlined">edit_square</i>, and then set its value to `true`.
3. Click **Confirm**.
4. Find **HERMES_API_SERVER_KEY**, click <i class="material-symbols-outlined">edit_square</i>, and then enter the value. Ensure the key meets the following requirements:

    - It must be at least 16 characters long.
    - It can only contain letters, numbers, and common symbols.
    - It cannot be a predictable placeholder value, such as "your_API_key".

5. Click **Confirm**, and then click **Apply**.

### Step 2: Get the Gateway API URL

1. Go to **Applications** > **Hermes Agent** > **Hermes Gateway API**.
2. Copy the endpoint URL. For example:
   ```
   https://baf3d7172.olaresdemo.olares.com
   ```

### Step 3: Verify the API is running

Open your browser and go to your gateway URL appended with `/health`:

```
https://{your-gateway-url}/health
```

If the API is enabled successfully, the page displays a response confirming the service is active. For example, `{"status": "ok", "platform": "hermes-agent"}`.

### Step 4: Connect your application

The following steps demonstrate how to connect with Open WebUI.

1. In Open WebUI, click your profile icon and select **Admin Panel**.
2. Go to **Settings** > **Connections**.
3. On the right of **Manage OpenAI API Connections**, click <i class="material-symbols-outlined">add</i> to add a new connection.

    ![Hermes Agent config in Open WebUI](/images/manual/use-cases/hermes-integrate-openwebui.png#bordered)
4. Configure the settings as follows:
    - **API Base URL**: Enter your Hermes Gateway API URL and append `/v1`. For example, `https://baf3d7172.olaresdemo.olares.com/v1`.
    - **Auth**: Select **Bearer**, and then enter the `HERMES_API_SERVER_KEY` you set previously.
5. Click <i class="material-symbols-outlined">refresh</i> to check the connection, and then click **Save**.
6. Go to the **New chat** page and verify that **hermes-agent** appears in the model drop-down list. You can start chatting with it now.

## Advanced configuration

To manually adjust parameters, edit the configuration files directly, and then restart the Hermes CLI to apply the changes.

1. Open the Files app from the Launchpad.
2. Go to **Data** > **hermesagent** > **home**, and locate the configuration files, such as `config.yaml` and `.env`.

The file structure and configuration options match the official defaults. For detailed parameter descriptions, see the [Hermes configuration guide](https://hermes-agent.nousresearch.com/docs/user-guide/configuration).

## FAQs

### How to manually restart the Hermes gateway?

You can restart the gateway manually using one of the following methods:

- **Use the Hermes CLI**

    This is the fastest method. Open the Hermes CLI from the Launchpad, and then run the following command:

    ```bash
    restart-gateway
    ```
- **Use the Hermes Dashboard**

    This is the most intuitive method. Open the Hermes Dashboard from the Launchpad, and then select **Restart Gateway** in the left sidebar.

- **Use Control Hub**

    Open Control Hub, and then go to **Browse** > **{username}** > **hermesagent-{username}** > **Deployments** > **hermesagent**, and then click **Restart** in the upper-right corner. This method completely restarts the entire service, which takes slightly longer.

### Why does the gateway fail to start after configuring the API?

Your gateway will fail to start if the configured API key does not meet Hermes security requirements. When this happens:
- The Gateway API displays an `upstream connect error`.
- The system logs show the message `[Api_Server] Refusing to start: API_SERVER_KEY is set to a placeholder value`.

To resolve this issue, reset your `HERMES_API_SERVER_KEY`:
1. Open Olares Settings, and then go to **Applications** > **Hermes Agent** > **Manage environment variables**.
2. Set a new key for `HERMES_API_SERVER_KEY` that meets the following requirements:

    - It must be at least 16 characters long.
    - It can only contain letters, numbers, and common symbols.
    - It cannot be a predictable placeholder value, such as "your_API_key".

3. Click **Save**, and then click **Apply**.

## Learn more

:::info Note on sudo commands
The Hermes container runs as an unprivileged user. Do not use instructions that require local `sudo` inside the container. Commands executed over SSH use the remote account's permissions. See [Manage LAN computers over SSH](hermes-ssh-1.12.7.md).
:::

- [CLI Interface](https://hermes-agent.nousresearch.com/docs/user-guide/cli): Explore advanced terminal commands.
- [Messaging Platforms](https://hermes-agent.nousresearch.com/docs/user-guide/messaging/): Connect Slack, Telegram, and other platforms.
- [Skills System](https://hermes-agent.nousresearch.com/docs/user-guide/features/skills): Install and manage skills.
- [Tools & Toolsets](https://hermes-agent.nousresearch.com/docs/user-guide/features/tools): Configure the tools available to your agent.
- [Tips & Best Practices](https://hermes-agent.nousresearch.com/docs/guides/tips): Improve your agent's setup and workflows.
- [Create a server in Discord](https://support.discord.com/hc/en-us/articles/204849977-How-do-I-create-a-server): Set up a server for your bot.
- [Find Discord IDs](https://support.discord.com/hc/en-us/articles/206346498-Where-can-I-find-my-User-Server-Message-ID): Find the user, server, and channel IDs used in bot configuration.
- [OpenClaw](openclaw.md): Set up another AI assistant on Olares.
