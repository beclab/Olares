---
outline: [2, 3]
title: Hermes Agent 2
description: Set up Hermes Agent 2 with Router, connect Discord, delegate work and manage skills and plugins.
head:
  - - meta
    - name: keywords
      content: "Olares, Hermes Agent 2, Router, default-chat, SSH sandbox, web terminal"
app_version: "1.0.1"
doc_version: "5.0"
doc_updated: "2026-12-22"
---

# Set up Hermes Agent 2 on Olares

Hermes Agent can update a shopping list as you give it more information in the same conversation. A fresh installation of Chart 1.0.1 uses the chat model you choose in Router. You can start in the browser without running `hermes setup` or entering an API key. The [legacy hermesagent guide](hermes.md) describes an older layout with separate shortcuts.

:::tip
This guide covers **Hermes Agent 2** (`hermesagent2`). Installing it leaves `hermesagent` untouched. See the optional transfer steps below.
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

## Install and open Hermes Agent

1. In Market, search for **Hermes Agent 2**. Check **Chart version** on the app page. The steps below use a fresh installation of Chart 1.0.1.
2. Click **Get**, then **Install**. Wait for Hermes Agent to appear in Launchpad.
3. Open **Hermes Agent 2** and start a new chat. This single shortcut also gives you access to the terminal.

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

1. Go to **Settings** > **Applications** > **Hermes Agent 2**. Use a password manager to generate 64 random hexadecimal characters for `GATEWAY_CHAT_KEY`. Legacy keys do not activate this API.
2. Set `API_SERVER_ENABLED` to `true`, save and wait for the app to start. Copy the internal **Hermes Gateway API** endpoint.
3. Configure your client.
   - **Open WebUI**. Add an OpenAI-compatible connection. Append `/v1` to the endpoint, enter the new API key and select `hermes-agent`.
   - **Hermes Workspace**. Set `HERMES_GATEWAY_URL` to the endpoint without `/v1` and `HERMES_API_TOKEN` to the key. Leave the Dashboard URL blank. This connection supports chat only. It does not sync Dashboard sessions, jobs or settings.
4. Ask a simple arithmetic question. For a 401 error, check the key including letter case. For a 404, check the switch, key format and URL. To disable access, set the switch to `false` and save.

## Transfer data from the legacy app (optional)

Install and open **Hermes Agent 2** first. Only the original `hermesagent` and `hermesagent2` installations are supported. You cannot transfer from a clone. The tool checks the source app ID and the original chat database without restricting the source chart version. This includes 1.3.54 from the stable market and 2.0.3 from the test market, which restored the original layout.

If the tool cannot find the chat database, check the source installation, data directory, and file permissions. If you have no history, start using the new app without transferring data. Do not create an empty database or overwrite files manually.

Back up `Data/hermesagent/`, `Data/hermesagent2/` and app settings. Transfer stops both apps and replaces the destination profile with selected legacy data. It keeps a rollback copy and does not merge histories.

Keep both apps installed. Transfer requires an existing chat database at `Data/hermesagent/home/state.db`. The snapshot must fit within 1 GiB uncompressed and 20,000 entries. Allow extra storage for working copies. If you have no history, start fresh. Snapshots may contain secrets. Never share them or run both methods at once.

### Use Lares

No migration skill is required. Sign in with an account that can manage both apps and access their files. The transfer does not create independent backups. The temporary ZIP is deleted after import.

> Migrate my old Hermes Agent data to Hermes Agent 2. Let me select the source and destination from the installed Hermes Agent apps. Preview the transfer using the destination's Market instructions and wait for my separate confirmation.

1. Check that the source is `hermesagent` and the destination is `hermesagent2`. The list may include other instances. If either is unclear or missing, stop and check Market.
2. Lares should read the English guide at `Data/hermesagent2/migration/README.md` and verify the script against the Market SHA-256. Stop if it proposes a manual copy or another tool.
3. Review the names, downtime, profile replacement and credentials. Selection alone does not authorize a transfer. After backing up, send `confirm` as a separate message in the same chat within 10 minutes. Preview again if time expires or the plan changes.

### Use Olares CLI from a computer

Alternatively, download and extract the [migration tool](/skills/olares-agent-migration.zip). Sign in to Olares CLI with access to both apps and their data. Run these Python 3 commands in the extracted `scripts` directory. On Windows, you can use `python` instead of `python3`.

```bash
python3 migrate.py hermes status
python3 migrate.py hermes migrate
```

Use an interactive terminal. Check the source and destination, then type `MIGRATE hermesagent2` for import or `ROLLBACK hermesagent2` for rollback. Press Enter to cancel. Piped input and confirmation flags are not accepted.

### Check the result

Compatible model settings, API keys and valid app-managed sign-ins can transfer. Sign in again if a session expired or was stored only in an external CLI. Hermes also reads the Telegram and Discord allowlists from the old app settings. Check the migrated settings before using an external account.

Slack uses the built-in plugin. For compatible Feishu configurations, migration downloads and installs the official plugin if automatic installation is allowed. Check the allowlist and original on/off state. If a plugin is unavailable or permissions conflict, review the saved settings before enabling the channel. Pair WhatsApp again.

**Why is the original app stopped?** The new app starts after a successful import. The original retains its data and stays stopped to avoid duplicate replies and scheduled jobs. To switch back, stop the new app before starting the original. Later changes do not sync back.

After `IMPORTED`, check `Data/hermesagent2/migration/result.json`, chat history, workspace files and custom skills. Review credentials, channels, schedules and skills. Some need reconfiguration. Compatible jobs and channels can start immediately. Installed packages and container environments stay behind.

### If the transfer stops

Keep both apps and all migration files. Check both apps in Market. Ask Lares to check the transfer status or run `python3 migrate.py hermes status`.

- **Preflight failed.** This attempt did not stop either app. Check your account, app sources, versions, script digest and chat database. If you have no history, you can start fresh.
- **Interrupted after shutdown.** Both apps may be stopped. Check connectivity, free space and app status. Wait for the previous command to exit before retrying the same operation. Never run transfers in parallel or delete requests or snapshots manually. Repeating a completed import preserves later edits.
- **`REJECTED` or a receipt mismatch.** Stop retrying and preserve the files. Contact support with the failed step and status only. Keep archives, keys and full logs private.

### Restore the destination profile

You can ask Lares to preview a data rollback using the destination's Market instructions and send `confirm` separately after checking the preview. Rollback leaves the original stopped.

To restore the destination profile, back up recent changes and run `python3 migrate.py hermes rollback`. After `ROLLED_BACK`, the imported profile remains in `Data/hermesagent2/agent/rolled-back/`. The tool blocks another import to protect this archive.

## Control file access

In Olares Settings, go to **Applications** > **Hermes Agent 2** > **Manage environment variables**. Enable `ALLOW_HOME_DIR_ACCESS` or `ALLOW_EXTERNAL_DIR_ACCESS` only when needed and apply the change. Basic chat requires neither permission.

## If the assistant does not reply

- Return to **Router** > **Default models**. If `default-chat` is unavailable, wait for the selected model to start or select a running model. Retry after **Callable** appears.
- If you cannot find **Terminal**, open a chat and expand its right sidebar. If the terminal fails to connect, reopen **Hermes Agent 2** from Launchpad while signed in to Olares.
