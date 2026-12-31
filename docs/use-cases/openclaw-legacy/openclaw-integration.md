---
outline: [2, 3]
description: Learn how to integrate OpenClaw with Discord by creating a bot, configuring channels, and authorizing your account.
head:
  - - meta
    - name: keywords
      content: Olares, OpenClaw, OpenClaw tutorial, OpenClaw learning, channel integration, Discord integration
app_version: "1.0.36"
doc_version: "2.2"
doc_updated: "2026-09-04"
---

# Integrate OpenClaw with Discord

:::info
This guide covers **OpenClaw (Legacy)** with chart 1.x.x or 2.x.x. For the new OpenClaw (chart 3.x.x), see [Connect OpenClaw to Discord](../openclaw-integration.md).
:::

Connect your agent to a Discord bot to chat with it remotely.

## Learning objectives

In this guide, you will learn how to:
- Create a Discord bot and generate an API token.
- Invite the bot to your Discord server with the required permissions.
- Connect the bot to OpenClaw and configure channel access policies.
- Pair your Discord account with the bot so you can chat with your agent.

## Prerequisites

- Discord account: Required to create the bot application.
- Discord server: A server where you have permissions to add bots.

## Step 1: Create a Discord bot

1. Log in to the [Discord Developer Portal](https://discord.com/developers/applications) with your Discord account.
2. Click **New Application**.

    ![New application in Discord developer portal](/images/manual/use-cases/new-app.png#bordered){width=90%}

3. Enter a name for the new app, agree to terms, and then click **Create**.

    ![Create an application window](/images/manual/use-cases/create-app.png#bordered){width=40%}

4. From the left sidebar, select **Bot**.
5. Scroll down to the **Privileged Gateway Intents** section and enable the following settings:

    - Presence Intent
    - Server Members Intent
    - Message Content Intent

6. Click **Save Changes**.
7. Scroll up to the **Token** section, click **Reset Token**, and then copy the generated token for your Discord bot. You need the token for channel configuration later in Control UI.

    ![Reset token](/images/manual/use-cases/reset-token.png#bordered)

## Step 2: Invite the bot to server

1. From the left sidebar, select **OAuth2**, and then find the **OAuth2 URL Generator** section:

    a. In **Scopes**, select **Bot** and **applications.commands**.

    ![OAuth2 URL Generator](/images/manual/use-cases/oauth21.png#bordered)

    b. Scroll down to **Bot Permissions**, set as the following image. You can modify the settings later.

    ![Bot permissions](/images/manual/use-cases/bot-permissions1.png#bordered)

2. Copy the **Generated URL** at the bottom.
3. Paste the URL into a new browser tab, select your Discord server from **Add to server**, click **Continue**, and then click **Authorize**.

    The bot is authorized and added to your server.

    ![Bot added to server](/images/manual/use-cases/bot-added.png#bordered)

## Step 3: Configure the channel

1. Open the Control UI, click the user account in the lower left, and then select **Settings**.
2. Select **Channels** from the left sidebar, locate **Discord**, and then click **Set up**.
3. In the **Set up Discord** window, review **How channels work**, scroll down, and then click **Continue**.
4. Configure the settings as follows:

   | Settings | Option |
   |:---------|:-------|
   | <nobr>Discord account</nobr> | Default (primary) |
   | How do you want to provide this Discord bot token | Enter Discord bot token |
   | <nobr>Enter Discord bot token</nobr> | Paste the bot token from [Step 1](#step-1-create-a-discord-bot) |
   | <nobr>Configure Discord channels access</nobr> | Yes |
   | <nobr>Discord channels access</nobr> | Open (allow all channels) |
   | Configure DM access policies now?<br>(default: pairing) | Yes |
   | <nobr>Discord DM access</nobr> | Review and continue |
   | <nobr>Discord DM policy</nobr> | Pairing (recommended) |
   | <nobr>Done. Channels updated.</nobr> | Continue |
   | <nobr>Channel configured</nobr> | Finish |

## Step 4: Authorize your account

For security, the bot does not talk to unauthorized users. You must pair your Discord account with the bot.

1. Open Discord and send a Direct Message (DM) to your new bot. The bot will reply with an error message containing a Pairing Code.
2. Open the OpenClaw CLI and enter the following command:

    ```bash
    openclaw pairing approve discord {Your-Pairing-Code}
    ```

3. Once approved, you can start chatting with your agent in Discord.

## Next steps

- [Optional: Enable web search](openclaw-web-access.md)
- [Manage skills and plugins](openclaw-skills.md)
