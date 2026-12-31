---
outline: [2, 3]
title: Hermes Agent (new app)
description: Set up Hermes Agent with Router, connect Discord, delegate work and manage skills and plugins.
head:
  - - meta
    - name: keywords
      content: "Olares, Hermes Agent, Router, default-chat, SSH sandbox, web terminal"
app_version: "3.0.1"
doc_version: "1.0"
doc_updated: "2026-12-31"
---

# Set up the new Hermes Agent on Olares

Hermes Agent can update a shopping list as you give it more information in the same conversation. A fresh installation of Chart 3.0.1 uses the chat model you choose in Router. You can start in the browser without running `hermes setup` or entering an API key. The [legacy hermesagent guide](hermes-legacy.md) describes an older layout with separate shortcuts.

:::tip Why is Hermes Agent a separate app?
As the upstream project has evolved, the way Hermes Agent runs, handles configuration, isolates tools and manages plugins has changed significantly. An in-place upgrade could invalidate existing settings, prevent older data from loading or interrupt services you rely on.

To protect your data and keep your current setup working, Olares offers **Hermes Agent** (`hermesagent2`) as a separate app. You can install it alongside the original app (`hermesagent`). Each app stores its data separately. Try the new app first, then use Lares to transfer selected data and decide whether to keep using the original.
:::

## Learning objectives

- Choose a chat model in Router and start a conversation.
- Revise a request without repeating the original details.
- Find the terminal and check the model and command settings.
- Connect Discord, delegate tasks and manage plugins.

## Prepare the model

Use Olares 1.12.8 or later and a chat model available in Router. For a local model, install a [model app](llm-base-apps.md) and let it finish loading.

1. Open **Router** from Launchpad and go to **Default models**.
2. Select your running model for `default-chat`. Wait until the status shows **Callable**. If the current model is already callable, leave it selected.

Choose a model with a context window of at least 64K tokens.

### Use a cloud model

As an administrator, in [Router](olares-router.md), open **LLM** > **Manage providers**, choose a provider and enter its API key. Select the model for `default-chat` in **Default models**. This affects every app using that default. Note the previous selection so you can switch back. A transferred profile that names a provider directly may still use that provider.

## Install and open Hermes Agent

The new app is listed as **Hermes Agent** (`hermesagent2`). The original app may appear as **Hermes Agent (Legacy)** or **Hermes Agent** (`hermesagent`). Check the app IDs if the titles match. Earlier releases called the new app **Hermes Agent 2**.

1. In Market, search for **Hermes Agent**. Check **Chart version** on the app page. The steps below use a fresh installation of Chart 3.0.1.
2. Click **Get**, then **Install**. Wait for Hermes Agent to appear in Launchpad.
3. Open **Hermes Agent** and start a new chat. This single shortcut also gives you access to the terminal.

:::warning
Only open files and run code you trust. Code in the SSH sandbox can act on your behalf in Hermes Agent. The app does not block connections to internal services. The web terminal can also read credentials and change your settings.
:::

## Update a shopping list

Send this example in the chat.

> On Saturday I have 12 guests. Each needs 2 bottles of water. I have 8 bottles. How many more should I buy?

You need 16 more bottles. In the same conversation, send a follow-up.

> Three more guests are coming. Everything else stays the same. How many bottles should I buy now?

The updated total is 22 more bottles. If the assistant asks for the original quantities, check that both messages are in the same conversation.

## Check your settings

In the chat, expand the right sidebar, click **+** and select **Terminal**. Run each command separately.

```bash
hermes config get model.default
hermes config get terminal.backend
```

The expected values are `default-chat` and `ssh`. Keep the SSH setting so the assistant runs commands in the sandbox. Choosing **Local** in the older setup wizard changes where commands run.

## Continue a conversation and delegate work

- In the web interface, reopen the saved conversation from the sidebar. To chat in the terminal, run `hermes chat` and enter `/exit` to return to the shell. To reopen a known CLI session, run `hermes chat --resume SESSION_ID` with its session ID.
- Run `hermes plugins list` and check that the default delegation plugin is enabled. In a new chat, ask the assistant to delegate a small read-only task, such as checking the shopping calculation independently. Review the delegated result before authorizing changes. A normal reply alone does not confirm delegation.

## Connect Discord

1. In the [Discord Developer Portal](https://discord.com/developers/applications), create an application. Under **Bot**, enable the message content intent for text messages and save the bot token securely.
2. In **OAuth2**, select the bot and application command scopes. Grant access to view and send messages in a private test channel. Open the generated link and invite the bot to your server.
3. In **Terminal**, run `hermes gateway setup`, select Discord and supply the token there. Restrict access to your [Discord user ID](https://support.discord.com/hc/en-us/articles/206346498-Where-can-I-find-my-User-Server-Message-ID). Save the settings. If prompted, [restart the Hermes Gateway](#restart-the-hermes-gateway).
4. Send the bot a direct message. If you receive a pairing code, run `hermes pairing list` and check the sender. Replace `CODE` in `hermes pairing approve discord CODE` with your own code. Check that the bot replies to a second message.

## Manage skills and plugins

- Run `hermes skills list` to see installed skills. Use `hermes skills search` with a topic and `hermes skills inspect` with the selected identifier before using `hermes skills install` with that identifier.
- New installations leave Google Gemini, Hermes Mobile, QQ Bot and Weixin disabled. To use QQ Bot, run `hermes plugins install qqbot --enable` and check `hermes plugins list`. Configure the account separately. Leave unused plugins disabled.
- Run `hermes config path` to locate the active configuration and `hermes config check` to check it. Use `hermes config edit` only after backing up the profile. Keep the terminal backend set to SSH.

## Check compatibility with older integrations

- **LAN computers**. The default SSH connection runs tools in the app sandbox. It does not log in to a separate computer. The [LAN guide](hermes-ssh.md) covers a separate SSH connection. Check paths and permissions before reusing those steps.

## Restart the Hermes Gateway

If a configuration change requires a Gateway restart, wait for active tasks to finish. In a chat, expand the right sidebar, click **+** and select **Terminal**.

Restarting the Gateway closes the web terminal connection. The SSH sandbox keeps running. Save your work before you restart. To keep a shell session, start it in tmux before you begin working.

### Keep a shell session with tmux

Hermes Agent includes tmux. Run the following command to create a session named `work` or return to it.

```bash
tmux new -As work
```

Run the commands you want to keep inside this session. Starting tmux later cannot move existing tasks into it.

### Restart and reconnect

Run the following command in **Terminal**. You can skip tmux if you don't need to keep the shell session.

```bash
hermes gateway restart
```

Wait for chat to reconnect, then reopen **Terminal**. If you started the `work` session, reattach to it.

```bash
tmux attach -t work
```

You should see your previous shell. If tmux cannot find the session, run `tmux ls` to check the session name. Save your work separately before restarting or upgrading the entire app. Those operations can replace the container and end tmux sessions.

## Give the assistant access to Olares (optional)

Open a chat and select **Terminal** in the right sidebar. The app includes Olares CLI and 12 Olares skills. Check the version and list the skills.

```bash
olares-cli version
olares-cli skills list
```

Chat works without a CLI login. To let the assistant use Olares, replace `USER@DOMAIN` with the Olares ID of a dedicated account with limited permissions. Enter the password and verification code only at the terminal prompts.

```bash
olares-cli profile login --olares-id USER@DOMAIN
olares-cli profile whoami
```

Check the account shown. The terminal CLI and assistant share a login in this app’s SSH sandbox. It persists across restarts. Your computer and other apps have separate logins. Scripts in the sandbox can use the account too. Run only trusted code. To remove local access, run `olares-cli profile list`, then run `olares-cli profile remove NAME` with the matching profile name.

## Connect Open WebUI or Hermes Workspace (optional)

The Gateway API is off by default. Clients with the key and access to the endpoint can invoke the assistant and its tools, including a signed-in Olares CLI. Share the key only with trusted clients.

1. Go to **Settings** > **Applications** > **Hermes Agent**. Use a password manager to generate 64 random hexadecimal characters for `GATEWAY_CHAT_KEY`. Legacy keys do not activate this API.
2. Set `API_SERVER_ENABLED` to `true`, save and wait for the app to start. Copy the internal **Hermes Gateway API** endpoint.
3. Configure your client.
   - **Open WebUI**. Add an OpenAI-compatible connection. Append `/v1` to the endpoint, enter the new API key and select `hermes-agent`.
   - **Hermes Workspace**. Set `HERMES_GATEWAY_URL` to the endpoint without `/v1` and `HERMES_API_TOKEN` to the key. Leave the Dashboard URL blank. This connection supports chat only. It does not sync Dashboard sessions, jobs or settings.
4. Ask a simple arithmetic question. For a 401 error, check the key including letter case. For a 404, check the switch, key format and URL. To disable access, set the switch to `false` and save.

## Transfer data from the legacy app (optional)

Install and open **Hermes Agent** first. Use the original installations, `hermesagent` → `hermesagent2`. Clones are unsupported. The tool checks the source app ID and database layout. The two apps can come from different supported sources. If you have no old chats, you can skip the transfer.

:::warning
Transfer stops both apps and **replaces the active profile in Hermes Agent**. Histories do not merge. The original data stays in place. Import only trusted data. Compatible channels and scheduled jobs can resume immediately. Disable any you want to review before you back up.
:::

| Data | What to expect |
| --- | --- |
| Conversations and files | Check chats, workspace files, memory and compatible custom skills. Review conflicts and tasks that need extra permissions. |
| Models | Compatible provider settings, API keys and valid app-managed sessions can transfer. Sign in again for expired sessions or credentials held only by an external CLI. |
| Channels | Check Telegram, Discord, Slack and Feishu credentials, allowed users and enabled states. Compatible settings carry over. Pair WhatsApp again. |
| Tools | Reinstall required Homebrew, pip and npm packages. |

Hermes reads the old app's channel settings, so your account needs access to them. Check **Settings** > **Applications** > **Hermes Agent** > **Manage environment variables**. Review the global `GATEWAY_ALLOWED_USERS` list and the channel lists `TELEGRAM_ALLOWED_USERS` and `DISCORD_ALLOWED_USERS`. Use comma-separated user IDs. These fields show settings overrides. A blank field does not prove that a migrated list is empty. Check the migration report and test with an allowed account and a second account that should be denied before relying on a channel.

Keys for `OPENAI_API_KEY` and `ANTHROPIC_API_KEY` managed through Olares integrations take priority over conflicting `.env` values. Reconnect API clients with the new Gateway API key. Slack is built in. If enabled and allowed, Feishu requires internet access to install its official plugin automatically.

### Back up both apps

1. Use an account that can manage both apps and read their files. Save their settings securely. Wait for active tasks to finish, stop both apps in Market and wait for both to show **Stopped**.
2. In Files, **copy** the entire `Data/hermesagent/` and `Data/hermesagent2/` folders, including hidden files, into separate folders in a private dated location outside both apps. Protect the copies as you would a password.
3. Check that nothing was skipped. In the copies, verify that `hermesagent/home/state.db` has a nonzero size and that you can read a known file from `hermesagent2/`. If access is denied or the copy is incomplete, stop and ask your administrator for help. Never create an empty database.
4. **Check free space.** Starting with Chart 3.0.1, the ZIP archive of `Data/hermesagent/home/` must be no larger than 5 GiB. The importer skips dependency caches and accepts up to 100,000 selected files totaling at most 5 GiB uncompressed. Caches can still count toward the ZIP size. Allow extra space for extraction and the rollback copy. Keep your own backups.

If you cancel after backing up and have not confirmed the transfer, start the original app in Market and leave the new one stopped.

### Use Lares

Use one migration method at a time. You can use Lares without installing a skill. The two apps can have the same name in Market, so use their app IDs. Start a new Lares chat, select a model that supports tool calls and send this message.

> Preview the data migration from hermesagent to hermesagent2 using the guide in Olares Files.

If Lares cannot find the guide, give it the path `drive/Data/hermesagent2/migration/README.md`.

1. If Lares asks you to choose the apps, select `hermesagent` as the source and `hermesagent2` as the destination. Selecting the apps only sets the direction.
2. Lares should check the script’s SHA-256 against the destination app’s Market listing before generating a preview. Stop if the check fails or Lares suggests copying files manually.
3. The preview leaves both apps and profiles unchanged. On the confirmation card, check that the direction is `hermesagent` → `hermesagent2`. Review the downtime, credential transfer and profile replacement. If the direction is wrong or unclear, or you only want a preview, select **Cancel**, submit and wait for Lares to confirm cancellation.
4. To proceed, make sure you have backed up both apps. Select **Confirm migration** and submit within 10 minutes of the preview.

Lares handles your selection. The tool checks the plan without reading chat history and cannot independently verify a click. Each plan works once. A new preview replaces the previous plan for the same account and app pair.

If the card is missing, dismissed or expired, check the migration status first. Do not confirm in a text reply. If the transfer has not started, retry in a new chat and ask Lares to use `ask_user_question` to show the card after the preview. You can also use the interactive CLI below. If either app changes state or the transfer stops unexpectedly, check the status before requesting another preview.

### Use Olares CLI from a computer

On your computer, [install and sign in to Olares CLI](../developer/cli-install.md). Run `olares-cli profile whoami` to check the account. Extract the [migration tool](/skills/olares-agent-migration.zip) and open an interactive terminal in `olares-agent-migration/scripts`. Check the SHA-256 of `hermes_transfer.py` against `MIGRATION_SHA256` on the Hermes Agent page in Market. If verification fails, check your installed version and follow its Market instructions to get the matching script. Never skip verification. Use Python 3. On Windows, `python` may replace `python3`.

```bash
python3 migrate.py hermes status
python3 migrate.py hermes migrate
```

Check the preview and type `MIGRATE hermesagent2` within 10 minutes. Press Enter alone to cancel. Piped input and confirmation flags are unsupported. Stop if verification fails.

### Check the result

If another Olares operation holds a lock, the tool retries once. Wait for it to finish before trying again.

Wait for the command to finish successfully. Check for `IMPORTED` with `pending: False` and verify the new app is running. If you see `pending: True`, wait for the command to finish or follow the interruption steps below. The original stays stopped to prevent duplicate replies and scheduled jobs. Open `Data/hermesagent2/migration/result.json`. Check `history` and any `review` entries for reasons and suggested actions. Open a known chat, send a harmless test message and verify the model, files, skills, channel permissions and schedules.

### If the transfer stops

Keep both apps and all migration files. Check both apps in Market. Ask Lares to check the transfer status or run `python3 migrate.py hermes status`.

- **Preflight failed.** This attempt did not stop either app. Check your account, app sources, versions, script digest and chat database. If you have no history, you can start fresh.
- **Interruption or timeout.** The new app may still be importing data. Keep both apps and all migration files. Check connectivity, free space, and app status. Don't start a second migration in parallel. If you see `IMPORTED` with `pending: False`, verify the results. Wait for the previous command to end and the new app to finish starting. If the status is still `IMPORTED` with `pending: True`, repeat the same migration command to verify the receipt and finish cleanup. This does not import the data again.
- **Import rejected (`REJECTED`).** Check `Data/hermesagent2/migration/result.json`. If validation fails, the new app tries to restore its pre-migration data. If you see `previousFailure: native`, check `failedReason` first. Restoring that data does not mean the migration succeeded.
- **Starting over.** If the import was rejected before the new app switched profiles, fix the reported problem, upgrade the new app or restart it once, then check the status again. There is no automatic retry. Only when you see `FRESH` with `pending: False` should you back up both apps again and confirm a new migration in Lares or with the same CLI.
- **Repeated rejection or `Receipt mismatch`.** Stop retrying and keep all migration files. Share only the failed step and status with support. Keep archives, keys, and full logs private.

### Switch back or undo the transfer

**To use the original again**, back up recent changes, stop **Hermes Agent** and start the original. No rollback is needed. Later changes do not sync between apps.

**To restore the pre-transfer profile in Hermes Agent**, first back up its current data. Keep the original stopped. Choose one method.

- In Lares, request a preview with the message below. Review the destination and the effect of rollback on the card. Select **Confirm rollback** and submit within 10 minutes, or select **Cancel** to keep the current profile.
- In the CLI, run `python3 migrate.py hermes rollback` and type `ROLLBACK hermesagent2` after checking the preview.

> Restore Hermes Agent (hermesagent2) to its state before the transfer. Preview the rollback using the destination's Market instructions and show a native single-choice confirmation card. Wait for my selection.

Rollback restores only the agent profile. Sandbox packages, the Olares CLI login and Olares app settings stay unchanged. After the command succeeds with `ROLLED_BACK`, check that the new app is running and the original remains stopped. The imported profile is archived under `Data/hermesagent2/agent/rolled-back/`. Keep this archive. The tool blocks another import to protect it.

## Control file access

In Olares Settings, go to **Applications** > **Hermes Agent** > **Manage environment variables**. Enable `ALLOW_HOME_DIR_ACCESS` or `ALLOW_EXTERNAL_DIR_ACCESS` only when needed and apply the change. Basic chat requires neither permission.

These permissions give the SSH sandbox read and write access to `/home/userdata/home/` and `/home/userdata/external/` respectively. Grant only what the task needs.

### Exchange a file with the sandbox

For a single file, open **Attachments** and select **Upload to sandbox**. Choose a non-sensitive CSV file up to 8 MiB. Click **Copy path**, paste it into chat and ask the assistant to summarize the file in `/home/sandbox/workspace/exchange/result.csv`. Enter `result.csv` in the panel and click **Download**. The exchange folder is shared across chats.

To check Homebrew, ask the assistant to run `brew --version` in the SSH sandbox. The web terminal uses a separate environment. Install only trusted dependencies with Homebrew, pip, uv or npm.

## If the assistant does not reply

- Return to **Router** > **Default models**. If `default-chat` is unavailable, wait for the selected model to start or select a running model. Retry after **Callable** appears.
- If you cannot find **Terminal**, open a chat and expand its right sidebar. If the terminal fails to connect, reopen **Hermes Agent** from Launchpad while signed in to Olares.
- If chat works but the terminal returns `503`, sign in again. Ask your administrator to check whether the app's ingress can resolve and reach the app domain over HTTPS. Keep the terminal private.
