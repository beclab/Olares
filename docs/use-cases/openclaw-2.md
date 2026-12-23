---
outline: [2, 3]
title: OpenClaw 2
description: Set up OpenClaw 2 with Router, personalize replies, connect messaging channels and configure web search.
head:
  - - meta
    - name: keywords
      content: "Olares, OpenClaw 2, Router, default-chat, SSH sandbox, web terminal"
app_version: "1.0.1"
doc_version: "5.0"
doc_updated: "2026-12-22"
---

# Set up OpenClaw 2 on Olares

OpenClaw can help you plan a purchase and adjust the quantities as your plans change. A fresh installation of Chart 1.0.1 uses the chat model you choose in Router. For a first chat in the Olares web interface, you can skip the setup wizard, Gateway Token and device approval steps in the [legacy clawdbot guide](openclaw.md).

:::tip
This guide covers **OpenClaw 2** (`openclaw`). Installing it leaves `clawdbot` untouched. See the optional transfer steps below.
:::

## Learning objectives

- Choose a chat model in Router and start a conversation.
- Revise a request without repeating the original details.
- Find the terminal and check the model and command settings.
- Save preferences and configure messaging and search.

## Prepare the model

Use Olares 1.12.8 or later and a chat model available in Router. For a local model, install a [model app](llm-base-apps.md) and let it finish loading.

1. Open **Router** from Launchpad and go to **Default models**.
2. Select your running model for `default-chat`. Wait until the status shows **Callable**. If the current model is already callable, leave it selected.

Choose a model that supports tools.

## Install and open OpenClaw

1. In Market, search for **OpenClaw 2**. Check **Chart version** on the app page. The steps below use a fresh installation of Chart 1.0.1.
2. Click **Get**, then **Install**. Wait for OpenClaw to appear in Launchpad.
3. Open **OpenClaw 2** and go to **Chat**. Save **OpenClaw CLI (SSH)** for configuration tasks.

:::warning
Only open files and run code you trust. Code in the SSH sandbox can act on your behalf in OpenClaw. The app does not block connections to internal services. The web terminal can also read credentials and change your settings.
:::

## Update a shopping list

Send this example in the chat.

> On Saturday I have 12 guests. Each needs 2 bottles of water. I have 8 bottles. How many more should I buy?

You need 16 more bottles. In the same conversation, send a follow-up.

> Three more guests are coming. Everything else stays the same. How many bottles should I buy now?

The updated total is 22 more bottles. If the assistant asks for the original quantities, check that both messages are in the same conversation.

## Check your settings

Open **OpenClaw CLI (SSH)** from Launchpad. Run each command separately.

```bash
openclaw config get agents.defaults.model.primary
openclaw config get agents.defaults.sandbox.backend
openclaw config validate
```

The first two commands should return `olares/default-chat` and `ssh`. The last command checks the configuration file. Use `openclaw onboard --classic` only if you intend to change the setup.

## Personalize OpenClaw

In **Chat**, ask OpenClaw to save a preference. For example:

> Call me Alex. Use short lists for shopping plans. Save this in USER.md, then tell me what changed.

Open **OpenClaw CLI (SSH)** and run `cd ~/.openclaw/live/workspace && ls -l USER.md IDENTITY.md SOUL.md`. Read the relevant file with `cat USER.md`. Keep personal preferences in `USER.md`, the assistant's name in `IDENTITY.md` and its tone and boundaries in `SOUL.md`. If the change is missing, ask for the specific file to be updated. Start a new conversation to see whether the preference carries over.

## Configure optional features

Use **OpenClaw CLI (SSH)** for these tasks. You can change one section at a time without repeating onboarding.

### Connect a messaging account

1. Create a bot with your messaging provider. For Discord, use the [Discord Developer Portal](https://discord.com/developers/applications) to create an application, configure the bot and invite it to a private test server. Give it only the channel permissions it needs.
2. Run `openclaw configure --section channels`. Choose your provider and supply the credentials in the terminal. Restrict access to your account or a private channel before enabling it.
3. Run `openclaw channels status --probe`. Send the bot a message from the allowed account. If the provider requests a pairing approval, verify the sender first. Signing in to Olares does not authorize external chat accounts.

### Enable search and inspect skills

- **Web search**. Run `openclaw configure --section web`, choose a provider and follow its credential prompts. Ask for a recent result with a source link. A working chat model alone does not confirm that search is available.
- **Skills**. Run `openclaw skills list` and `openclaw skills check`. Use `openclaw skills info NAME` with the name from the list to identify missing requirements. Check `openclaw skills install --help` before installing a trusted skill.
- **Plugins**. Run `openclaw plugins list`. To adjust the enabled plugins, run `openclaw configure --section plugins`. Install dependencies in the environment where the tool runs. The CLI and the SSH sandbox have separate filesystems.

### Check the model and device connection

For long tasks, prefer a model with at least 64K context and tool support. Check the actual context limit in **Router** > **LLM** on the model card. If a request exceeds the limit, shorten the conversation or choose a model with more capacity. To change the shared default, use Router. Changing it can affect other apps.

The Olares web entrance uses trusted proxy authentication. A mobile client can require a different connection method. The [older mobile instructions](openclaw-mobile.md) describe a separate pairing flow. Do not change Gateway authentication or expose the port to reproduce that flow.

## Restart the OpenClaw Gateway

If a configuration change requires a Gateway restart, wait for active tasks to finish. Open **OpenClaw CLI (SSH)** from Launchpad and run the following command.

```bash
openclaw gateway restart
```

The terminal and SSH sandbox stay open. Chat may disconnect briefly. When it reconnects, send a short message to check that OpenClaw responds.

## Give the assistant access to Olares (optional)

Open **OpenClaw CLI (SSH)** in Launchpad. The app includes Olares CLI and 12 Olares skills. Check the version and list the skills.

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

## Transfer data from the legacy app (optional)

Install and open **OpenClaw 2** first. Only the original `clawdbot` and `openclaw` installations are supported. You cannot transfer from a clone. The tool checks the source app ID and the original chat database without restricting the source chart version. This includes 1.0.58 from the stable market and 2.0.2 from the test market, which restored the original layout.

If the tool cannot find the chat database, check the source installation, data directory, and file permissions. If you have no history, start using the new app without transferring data. Do not create an empty database or overwrite files manually.

Back up `Data/clawdbot/`, `Data/openclaw/` and app settings. Transfer stops both apps and replaces the destination profile with selected legacy data. It keeps a rollback copy and does not merge histories.

Keep both apps installed. Transfer requires an existing chat database at `Data/clawdbot/config/agents/main/agent/openclaw-agent.sqlite`. The snapshot must fit within 1 GiB uncompressed and 20,000 entries. Allow extra storage for working copies. If you have no history, start fresh. Snapshots may contain secrets. Never share them or run both methods at once.

### Use Lares

No migration skill is required. Sign in with an account that can manage both apps and access their files. The transfer does not create independent backups. The temporary ZIP is deleted after import.

> Migrate my old OpenClaw data to OpenClaw 2. Let me select the source and destination from the installed OpenClaw apps. Preview the transfer using the destination's Market instructions and wait for my separate confirmation.

1. Check that the source is `clawdbot` and the destination is `openclaw`. The list may include other instances. If either is unclear or missing, stop and check Market.
2. Lares should read the English guide at `Data/openclaw/migration/README.md` and verify the script against the Market SHA-256. Stop if it proposes a manual copy or another tool.
3. Review the names, downtime, profile replacement and credentials. Selection alone does not authorize a transfer. After backing up, send `confirm` as a separate message in the same chat within 10 minutes. Preview again if time expires or the plan changes.

### Use Olares CLI from a computer

Alternatively, download and extract the [migration tool](/skills/olares-agent-migration.zip). Sign in to Olares CLI with access to both apps and their data. Run these Python 3 commands in the extracted `scripts` directory. On Windows, you can use `python` instead of `python3`.

```bash
python3 migrate.py openclaw status
python3 migrate.py openclaw migrate
```

Use an interactive terminal. Check the source and destination, then type `MIGRATE openclaw` for import or `ROLLBACK openclaw` for rollback. Press Enter to cancel. Piped input and confirmation flags are not accepted.

### Check the result

Compatible model settings, API keys and valid app-managed sign-ins can transfer. Sign in again if a session expired or was stored only in an external CLI. Check the migrated settings before using an external account.

For supported configurations, migration installs missing Slack or Feishu plugins as needed. Internet access is required for downloads. Check the allowlist and original on/off state. If a plugin is unavailable or permissions conflict, review the saved settings before enabling the channel. Pair WhatsApp again.

**Why is the original app stopped?** The new app starts after a successful import. The original retains its data and stays stopped to avoid duplicate replies and scheduled jobs. To switch back, stop the new app before starting the original. Later changes do not sync back.

After `IMPORTED`, check `Data/openclaw/migration/result.json`, chat history, workspace files and custom skills. Review credentials, channels, schedules and skills. Some need reconfiguration. Compatible jobs and channels can start immediately. Installed packages and container environments stay behind.

### If the transfer stops

Keep both apps and all migration files. Check both apps in Market. Ask Lares to check the transfer status or run `python3 migrate.py openclaw status`.

- **Preflight failed.** This attempt did not stop either app. Check your account, app sources, versions, script digest and chat database. If you have no history, you can start fresh.
- **Interrupted after shutdown.** Both apps may be stopped. Check connectivity, free space and app status. Wait for the previous command to exit before retrying the same operation. Never run transfers in parallel or delete requests or snapshots manually. Repeating a completed import preserves later edits.
- **`REJECTED` or a receipt mismatch.** Stop retrying and preserve the files. Contact support with the failed step and status only. Keep archives, keys and full logs private.

### Restore the destination profile

You can ask Lares to preview a data rollback using the destination's Market instructions and send `confirm` separately after checking the preview. Rollback leaves the original stopped.

To restore the destination profile, back up recent changes and run `python3 migrate.py openclaw rollback`. After `ROLLED_BACK`, the imported profile remains in `Data/openclaw/agent/rolled-back/`. The tool blocks another import to protect this archive.

## Control file access

In Olares Settings, go to **Applications** > **OpenClaw 2** > **Manage environment variables**. Enable `ALLOW_HOME_DIR_ACCESS` or `ALLOW_EXTERNAL_DIR_ACCESS` only when needed and apply the change. Basic chat requires neither permission.

## If the assistant does not reply

- Return to **Router** > **Default models**. If `default-chat` is unavailable, wait for the selected model to start or select a running model. Retry after **Callable** appears.
- If the web page asks for a token, check the chart version and reopen **OpenClaw 2** from Launchpad while signed in to Olares. Do not paste a token into chat.
