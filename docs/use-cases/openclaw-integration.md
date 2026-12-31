---
outline: [2, 3]
title: Connect OpenClaw to Discord
description: Connect a Discord bot to OpenClaw on Olares, configure channel access, and pair your Discord account to chat with your agent by direct message.
head:
  - - meta
    - name: keywords
      content: Olares, OpenClaw, Discord bot, server channel, direct messages, pairing, allowlist
app_version: "3.0.2"
doc_version: "1.0"
doc_updated: "2026-12-31"
---

# Connect OpenClaw to Discord

Connect your agent to a Discord bot to chat with it remotely.

If you use **OpenClaw (Legacy)**, follow the [legacy Discord guide](openclaw-legacy/openclaw-integration.md).

## Learning objectives

- Create a Discord bot and generate an API token.
- Invite the bot to your Discord server with the required permissions.
- Connect the bot to OpenClaw and configure channel access policies.
- Pair your Discord account with the bot to chat with OpenClaw.

## Prerequisites

- Olares 1.12.8 or later.
- [OpenClaw](openclaw.md#install-openclaw) installed and ready for [browser chat](openclaw.md#chat-with-openclaw) with a model that supports tool calls.
- A Discord account and a [private Discord server](https://support.discord.com/hc/en-us/articles/204849977-How-do-I-create-a-server) where you have permission to add bots.

## Step 1: Create a Discord bot

Create an application in the Discord Developer Portal and generate a token to connect your bot to OpenClaw.

1. Log in to the [Discord Developer Portal](https://discord.com/developers/applications) with your Discord account.
2. Click **New Application**.
3. Enter a name for the new app, agree to the terms, and then click **Create**.
4. From the left sidebar, select **Bot**.
5. Scroll down to the **Privileged Gateway Intents** section and enable only **Message Content Intent**.
6. Click **Save Changes**.
7. Scroll up to the **Token** section, click **Reset Token**, and then copy the generated token for your Discord bot. Save it for Step 3 before leaving the page.

   ![Reset Token on the Bot page](/images/manual/use-cases/reset-token.png#bordered)

## Step 2: Invite the bot to your Discord server

Use Discord's OAuth2 URL Generator to create an invitation link for your bot.

1. From the left sidebar, select **OAuth2**, and then find the **OAuth2 URL Generator** section.

   a. Under **Scopes**, select **bot** to add the bot to your server and **applications.commands** to let it register slash commands.

   b. Under **Bot Permissions**, select **View Channels**, **Send Messages**, and **Read Message History** so the bot can follow and respond to conversations in server channels.

2. Copy the **Generated URL** at the bottom.
3. Open the URL in a new browser tab, select your Discord server from **Add to server**, and click **Continue**.
4. Review the permissions requested by the bot and click **Authorize** to grant them.

## Step 3: Connect your bot to OpenClaw

Now that the bot has joined your Discord server, use its token to connect it to OpenClaw and choose which channels it can respond in.

:::warning Before using the bot in a shared channel
When you use the same OpenClaw agent for direct messages and shared channels, both share the same workspace. Other channel members may be able to ask the bot to access your personal files and saved memories.

If you want to keep your personal data private, use a separate OpenClaw instance for shared channels.
:::

1. In Discord, [find and save your server ID and channel ID](https://support.discord.com/hc/en-us/articles/206346498-Where-can-I-find-my-User-Server-Message-ID) for the OpenClaw setup wizard.

   a. Go to **User Settings** > **Advanced** and turn on **Developer Mode**.

   b. Right-click your private server's icon, go to **Copy Server Info**, and then select **Copy Server ID**. Paste the ID into a text editor.

   c. Right-click the text channel where you want to use the bot, such as **#general**, and select **Copy Channel ID**. In the text editor, type `/` after the server ID and paste the channel ID.

2. Open **OpenClaw CLI (SSH)** from Launchpad.
3. Install the Discord plugin. At **Proceed with installation**, type `y` and press **Enter**.

   ```bash
   openclaw plugins install @openclaw/discord
   ```

4. Start the channel setup wizard.

   ```bash
   openclaw configure --section channels
   ```

5. Select **Add or update channels**, then **Discord (Bot API)**. Use the following settings.

   | Prompt | What to select or enter |
   |:---|:---|
   | **How do you want to provide this Discord bot token?** | Select **Enter Discord bot token**. |
   | **Enter Discord bot token** | Paste the bot token from [Step 1](#step-1-create-a-discord-bot). |
   | **Configure Discord channels access?** | Select **Yes**. |
   | **Discord channels access** | Select **Allowlist (recommended)**. |
   | **Discord channels allowlist** | Paste the IDs in the format `server ID/channel ID`, for example, `123456789012345678/987654321098765432`. |
   | **Select a channel** | Select **Finished** at the bottom of the list. |
   | **Configure DM access policies now?** | Select **No** to keep the default pairing policy. |
   | **Set up administration from your own chat account?** | Select **Skip for now**. You don't need administrator access to chat. |

6. When you see `Configuration updated`, check the connection.

   ```bash
   openclaw channels status --probe
   ```

7. Look for your bot's name, `connected`, and `works` on the Discord line.

## Step 4: Pair your Discord account with the bot

For security, you must authorize your Discord account before you can chat with OpenClaw through direct messages.

1. Open Discord and send a direct message (DM) to your bot. The bot replies with your Discord user ID and a pairing code.
2. In **OpenClaw CLI (SSH)**, list pending pairing requests.

   ```bash
   openclaw pairing list discord
   ```

   Find the request whose `Code` and `discordUserId` match the pairing code and user ID in the bot's reply.

3. Approve your request. Replace `PAIRING_CODE` with the code from the bot's reply.

   ```bash
   openclaw pairing approve discord PAIRING_CODE
   ```

4. When you see `Approved discord sender`, return to Discord and send your question again. You can now chat with your agent in Discord.

## Next steps

- [Enable web search](openclaw-web-access.md)
- [Manage skills and plugins](openclaw-skills.md)
