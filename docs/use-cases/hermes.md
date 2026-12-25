---
connectionVersion: "1.12.8"
connectionLatestPath: /use-cases/hermes
connectionVersions: ["1.12.8", "1.12.7"]
outline: [2, 3]
description: Set up Hermes Agent on Olares with a local chat model. Analyze spending in a CSV file, complete complex tasks with subagents, manage Olares apps, and connect to Discord or Open WebUI.
head:
  - - meta
    - name: keywords
      content: Olares, Hermes Agent, Glimmer, Router, sandbox, skills, subagent, Olares CLI, Discord, Open WebUI
app_version: "1.0.3"
doc_version: "4.0"
doc_updated: "2026-12-25"
---

<script setup>
import { withBase } from 'vitepress'
</script>

# Run Hermes Agent on Olares

<VersionRouteSelect />

Hermes Agent is an AI assistant from Nous Research that uses a language model to turn your instructions into actions. It can run commands, analyze files, and save procedures as reusable skills.

On Olares, Hermes uses Router's default chat model. You can start chatting in your browser without entering a model API key or creating a separate Hermes account. With the built-in Olares skills, you can also ask Hermes to check which apps are running or how much GPU memory is available.

## Learning objectives

- Install Hermes Agent on Olares.
- Chat with Hermes in your browser, in the terminal, or through a Discord bot.
- Analyze uploaded files or files already stored on Olares.
- Save a recurring task as a skill and reuse it in a new chat.
- Track the work Hermes delegates to subagents and review their findings.
- Manage your Olares device from chat using Olares CLI and the built-in skills.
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

:::info Which version do I have?
Check **Chart version** on the app's detail page in Market. This guide covers Chart 1.0.3 (Hermes Agent 1.0.5). For Chart 1.3.51, see the [Legacy guide](hermes-1.12.7.md).
:::

1. Open Market and search for "Hermes Agent".
2. Select **Hermes Agent** without the **Legacy** label.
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
7. Scroll up to the **Token** section, click **Reset Token**, and then copy the generated token for your Discord bot. You need the token for messaging platform configuration later in the Hermes CLI.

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

## Work with files in Hermes Agent

To work with a single file, upload it to Hermes without granting access to the rest of the folder. To work with multiple files already on Olares, you can give Hermes direct access to the directory where they're stored.

### Upload a file to Hermes Agent

Hermes can answer questions about a file, summarize its contents, or analyze the data. You can view the results in the chat or ask Hermes to save them in a file you can download.

You can use your own file or download <a :href="withBase('/examples/hermes/expenses.csv')" download>expenses.csv</a> to follow along. In this example, you'll ask Hermes to break down December spending by category.

1. In a browser chat, click **Attachments** in the lower-right corner.
2. Click **Choose File**, select your file, then click **Upload to sandbox**. Each file can be up to 8 MiB.
3. Click **Copy path**, then **Close** to return to the chat.
4. Paste the path into your message and tell Hermes what you need. To download the results later, ask Hermes to save them in the same folder, as in the following example.

   ```text
   How much did I spend in December according to /home/sandbox/workspace/exchange/expenses.csv?
   Break it down by category and tell me where I spent the most.
   Save the totals by category as /home/sandbox/workspace/exchange/spending-summary.csv.
   Leave the original file unchanged.
   ```

5. If **Approval needed** appears, review the command and click **Run**.
6. Review the results in the chat.

   ![Hermes shows December spending by category and the path to spending-summary.csv in the chat](/images/manual/use-cases/hermes-spending-summary.jpg#bordered)

7. (Optional) To download the result, open **Attachments**, enter the file name under **Retrieve a generated file**, and click **Download**. In this example, the file name is `spending-summary.csv`.

You can reuse files in the exchange folder in any chat on the same Hermes instance without uploading them again.

### Access local files on Olares

Hermes can work with files in **Home** and on storage devices connected to Olares, such as USB drives listed under **External** in Files.

Direct access is off by default. Grant access only to the directory you need. Hermes can read and write files in the entire directory, including its subfolders.

1. In Olares Settings, go to **Applications** > **Hermes Agent** > **Manage environment variables**.
2. Find the environment variable for the directory you want to access. This example uses `ALLOW_HOME_DIR_ACCESS`.

   | Directory in Files | Environment variable | Path to use in chat |
   | --- | --- | --- |
   | **Home** | `ALLOW_HOME_DIR_ACCESS` | `/home/userdata/home/` |
   | **External** | `ALLOW_EXTERNAL_DIR_ACCESS` | `/home/userdata/external/` |

3. Click <i class="material-symbols-outlined">edit_square</i> next to the variable, select `true`, and click **Confirm**.
4. Click **Apply** and wait for Hermes Agent to restart.
5. To verify access, ask Hermes about a folder in **Home** from a browser chat. This example uses **Home** > **Documents** > **Travel**. Replace the folder names with your own.

   ```text
   My Home folder in Olares Files is at /home/userdata/home/
   What's taking up the most space in my Travel folder under Documents?
   Show the file count and total size by file type. Skip subfolders.
   ```

6. If **Approval needed** appears, review the command and click **Run**.
7. Review the results in the chat.

## Create and reuse a skill

If you often repeat a task, you can save the steps as a skill. In a new chat, Hermes can recognize a similar request and use the skill automatically. You can also ask Hermes to use a skill by name.

In this example, you'll use the [December spending analysis](#upload-a-file-to-hermes-agent) to create a skill that breaks down spending by category and saves a separate CSV for each month.

1. In the chat where Hermes analyzed your December expenses, ask it to save the workflow as a skill.

   ```text
   Save this workflow as a skill called monthly-expense-summary.
   Use the CSV I provide each time and save a separate summary for that month.
   Leave the original file unchanged. Keep my transactions and totals out of the skill.
   ```

2. When Hermes confirms that it saved the skill, click **New chat**.
3. Choose a CSV for another month or download <a :href="withBase('/examples/hermes/october-expenses.csv')" download>october-expenses.csv</a> to follow along. Upload the file and copy its path.
4. Ask for a summary and paste the file path into your message.

   ```text
   Can you give me a summary of my October spending?
   My transactions are in /home/sandbox/workspace/exchange/october-expenses.csv.
   ```

5. Review the spending breakdown in the chat. To check whether Hermes used the skill, expand **Worked for** above the reply and look for **Loaded skill: monthly-expense-summary**.

   ![Hermes loads monthly-expense-summary and shows October spending by category and the path to the summary CSV](/images/manual/use-cases/hermes-reuse-skill.jpg#bordered)

## Complete complex tasks with subagents

When a task has several independent parts, Hermes can have subagents work on them in parallel and combine their findings in one response. Hermes decides when to use subagents, or you can specify which parts to delegate.

In this example, you'll ask Hermes to compare three Italian cities and recommend one for a family trip.

1. In **Chats**, click **New chat**.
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

   ![Three subagents researching Rome, Florence, and Venice in the expanded task list above the message box](/images/manual/use-cases/hermes-subagents-italy.jpg#bordered)

4. Review the comparison and recommendation in the chat. To read the individual reports, expand **Subagent Tasks Completed**.

## Manage Olares with Hermes Agent

You can manage your Olares device directly in chat. Hermes uses the built-in Olares skills and Olares CLI to carry out your requests, such as managing files, checking app status, or monitoring resource usage.

1. In a chat, expand the right sidebar, click **+**, and select **Terminal**.
2. Log in using the following command. Replace `laresprime@olares.com` with your Olares ID.

   ```bash
   olares-cli profile login --olares-id laresprime@olares.com
   ```

   :::warning
   Hermes and scripts in its sandbox can use your account's permissions. Sign in with an account that has only the permissions needed for your tasks.
   :::

3. Enter your password in the terminal. If prompted, enter your verification code there too.
4. Run the following command and verify that the Olares ID and role match the account you want Hermes to use.

   ```bash
   olares-cli profile whoami
   ```

5. Return to the chat and tell Hermes what you need. For example, you can ask about GPU memory before starting another local model.

   ```text
   How much GPU memory is in use on my Olares device,
   and how much is still available?
   ```

:::tip Revoke Hermes Agent's access to your Olares account
In the Hermes terminal, run the following command to remove the profile and its stored token from the sandbox. Replace `laresprime@olares.com` with the Olares ID you used to log in.

```bash
olares-cli profile remove laresprime@olares.com
```
:::

## Manage LAN computers over SSH

You can also ask Hermes to run commands and scripts on other computers on your local network.

By default, Hermes uses SSH to connect to a sandbox, a separate workspace where it can run commands and install software with less risk of affecting its own environment. This connection is already configured for you.

To manage another computer on your network, you need to set up a separate SSH connection from the sandbox to that computer.

For setup instructions and examples, see [Manage LAN computers with Hermes Agent over SSH](hermes-ssh.md).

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

## FAQs

### Why isn't Hermes replying in a new chat?

If you're using **Default Chat**, check whether the model is available in Router.

1. Open Router, go to **Default models**, and find `default-chat`.
2. If the selected model is unavailable, wait for it to start or [select a running model](olares-router.md#choose-a-default-system-name). Changing `default-chat` affects all apps that use it.
3. When the status shows **Callable**, return to Hermes and resend your message.

### Why does the web terminal return a 503 error?

If you can chat with Hermes but the web terminal returns a `503` error, sign out of Olares, sign back in, and reopen Hermes Agent from Launchpad.

If the error persists, ask your administrator to check whether the app's ingress service can resolve the app's domain name and reach it over HTTPS.

### How do I restart the Hermes gateway?

1. In a chat, expand the right sidebar, click **+**, and select **Terminal**.
2. Run the following command.

   ```bash
   hermes gateway restart
   ```

3. Wait for Hermes to show **Connected**, then reopen **Terminal** if needed.

:::details Keep a terminal session running across a gateway restart
If a script takes a long time to process your files, start it in `tmux` so it can keep running during a gateway restart.

1. Before starting your task, run `tmux new -As work` in **Terminal**.
2. Start your task in that session.
3. After the gateway restarts, open a new terminal and run `tmux attach -t work`. If you can't find the session, run `tmux ls` to check its name.

Restarting or upgrading the entire app can end the session.
:::

### What if I receive a pairing code in Discord?

If the bot sends you a pairing code, approve your Discord account in Hermes Agent.

1. In Hermes Agent, open **Terminal** and run the following command to list pending requests.

   ```bash
   hermes pairing list
   ```

2. Check that the pending request is from your Discord account.
3. Run the following command. Replace `CODE` with the code the bot sent you.

   ```bash
   hermes pairing approve discord CODE
   ```

4. Return to Discord and send the bot another direct message.

### Why is the Gateway API unavailable after I set the API key?

The Gateway API is off by default. Setting a key alone doesn't enable it. If you used Hermes Agent Legacy, its `HERMES_API_SERVER_KEY` setting doesn't apply to the new app.

1. In Olares Settings, go to **Applications** > **Hermes Agent** > **Manage environment variables**.
2. Make sure `GATEWAY_CHAT_KEY` contains 64 random hexadecimal characters and `API_SERVER_ENABLED` is `true`. If you need to change either setting, follow [Enable the Gateway API](#step-1-enable-the-gateway-api).
3. Make sure your client uses the same key you set for `GATEWAY_CHAT_KEY`.

## Learn more

- [CLI Interface](https://hermes-agent.nousresearch.com/docs/user-guide/cli): Explore advanced terminal commands.
- [Messaging Platforms](https://hermes-agent.nousresearch.com/docs/user-guide/messaging/): Connect Hermes to Slack, Telegram, and other platforms.
- [Skills System](https://hermes-agent.nousresearch.com/docs/user-guide/features/skills): Install and manage skills.
- [Tools & Toolsets](https://hermes-agent.nousresearch.com/docs/user-guide/features/tools): Choose which tools Hermes can use.
- [Create a server in Discord](https://support.discord.com/hc/en-us/articles/204849977-How-do-I-create-a-server): Set up a server for your bot.
- [Find Discord IDs](https://support.discord.com/hc/en-us/articles/206346498-Where-can-I-find-my-User-Server-Message-ID): Find your Discord user, server, and channel IDs.
- [Olares CLI overview](../developer/cli-overview.md): Learn how AI agents can manage your Olares device.
