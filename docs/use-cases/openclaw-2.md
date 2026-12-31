---
outline: [2, 3]
title: OpenClaw (new app)
description: Set up OpenClaw with Router, personalize replies, connect messaging channels and configure web search.
head:
  - - meta
    - name: keywords
      content: "Olares, OpenClaw, Router, default-chat, SSH sandbox, web terminal"
app_version: "3.0.5"
doc_version: "1.1"
doc_updated: "2026-12-31"
---

# Set up the new OpenClaw on Olares

OpenClaw can help you plan a purchase and adjust the quantities as your plans change. A fresh installation of Chart 3.0.5 uses the chat model you choose in Router. For a first chat in the Olares web interface, you can skip the setup wizard, Gateway Token and device approval steps in the [legacy clawdbot guide](openclaw.md).

:::tip Why is OpenClaw a separate app?
As the upstream project has evolved, the way OpenClaw runs, handles configuration, isolates tools and manages plugins has changed significantly. An in-place upgrade could invalidate existing settings, prevent older data from loading or interrupt services you rely on.

To protect your data and keep your current setup working, Olares offers **OpenClaw** (`openclaw`) as a separate app. You can install it alongside the original app (`clawdbot`). Each app stores its data separately. Try the new app first, then use Lares to transfer selected data and decide whether to keep using the original.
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

### Use a cloud model

As an administrator, in [Router](olares-router.md), open **LLM** > **Manage providers**, choose a provider and enter its API key. Select the model for `default-chat` in **Default models**. This affects every app using that default. Note the previous selection so you can switch back. A transferred profile that names a provider directly may still use that provider.

## Install and open OpenClaw

The new app is listed as **OpenClaw** (`openclaw`). The original app may appear as **OpenClaw (Legacy)** or **OpenClaw** (`clawdbot`). Check the app IDs if the titles match. Earlier releases called the new app **OpenClaw 2**.

1. In Market, search for **OpenClaw**. Check **Chart version** on the app page. The steps below use a fresh installation of Chart 3.0.5.
2. Click **Get**, then **Install**. Wait for OpenClaw to appear in Launchpad.
3. Open **OpenClaw** and go to **Chat**. Save **OpenClaw CLI (SSH)** for configuration tasks.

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

:::warning Before adding a group
Direct and group chats with the same agent share a workspace. By default, group members can ask the agent to search your notes with `memory_search` and read them with `memory_get`, including notes in `MEMORY.md`. Even if you disable both tools, `read` and `exec` can still access shared files. Use a separate OpenClaw instance for groups that should not see your personal files.
:::

1. Create a bot with your messaging provider. For Discord, use the [Discord Developer Portal](https://discord.com/developers/applications) to create an application, configure the bot and invite it to a private test server. Give it only the channel permissions it needs.
2. Run `openclaw configure --section channels`. Choose your provider and supply the credentials in the terminal. Restrict access to your account or a private channel before enabling it.
3. Run `openclaw channels status --probe`. Send the bot a message from the allowed account. If the provider requests a pairing approval, verify the sender first. Signing in to Olares does not authorize external chat accounts.

### Set up web search

Starting with Chart 3.0.2, the default SSH sandbox allows `web_search`, `web_fetch`, `memory_search` and `memory_get`. Upgrades preserve custom sandbox tool permissions. If a tool is unavailable, run `openclaw sandbox explain` to check the sandbox policy.

Use `web_search` to find pages and `web_fetch` to read a URL you already have. Search requires a provider. To use SearXNG on Olares, follow these steps.

1. Install SearXNG from Market. In **Settings** > **Applications** > **SearXNG** > **Entrances**, select **SearXNG** and copy the **Endpoint** URL.
2. In **OpenClaw CLI (SSH)**, run `openclaw configure --section web`. Enable web search, choose **SearXNG Search** and paste the URL into **SearXNG Base URL**. Install the SearXNG plugin if prompted and enable web fetch.
3. Open a new chat and ask OpenClaw to search for the official Python website and fetch `https://example.com/`. Check that it returns a link to `python.org` and the heading “Example Domain”.

### Allow another sandbox tool

This example adds the `pdf` tool for PDF analysis. To allow another tool, replace `pdf` with its tool ID. The change also applies to group chats that use this policy. Deny rules and model requirements still apply.

1. In **OpenClaw CLI (SSH)**, check the extra tools and save the output so you can undo the change.

   ```bash
   openclaw config get tools.sandbox.tools.alsoAllow --json
   ```

2. To add `pdf` to the four defaults, run the following command. It replaces the entire list. The first array is the new list. The second array must match your current list, in order. If your list differs, use your saved list for both arrays and append `"pdf"` only to the first.

   ```bash
   openclaw config set tools.sandbox.tools.alsoAllow \
     '["web_search","web_fetch","memory_search","memory_get","pdf"]' \
     --strict-json \
     --expect-current-json '["web_search","web_fetch","memory_search","memory_get"]'
   ```

   If the check fails, read the current list again before retrying. If step 1 returns `Config path is valid but unset`, use this command instead. It only creates a missing list.

   ```bash
   openclaw config set tools.sandbox.tools.alsoAllow '["pdf"]' --strict-json --expect-current-absent
   ```

3. Run `openclaw config validate`, then `openclaw sandbox explain`. Check that `pdf` and the tools you kept appear under `allow`. You do not need to restart the Gateway for this change.

To remove the permission, read the current list again. Repeat the update with only `"pdf"` removed from the first array, then repeat step 3.

### Check skills and plugins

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

Install and open **OpenClaw** first. Use the original installations, `clawdbot` → `openclaw`. Clones are unsupported. The tool checks the source app ID and database layout. The two apps can come from different supported sources. If you have no old chats, you can skip the transfer.

:::warning
Transfer stops both apps and **replaces the active profile in OpenClaw**. Histories do not merge. The original data stays in place. Import only trusted data. Compatible channels and scheduled jobs can resume immediately. Disable any you want to review before you back up.
:::

| Data | What to expect |
| --- | --- |
| Conversations and files | Check chats, workspace files, memory and compatible custom skills. Review conflicts and tasks that need extra permissions. |
| Models | Compatible provider settings, API keys and valid app-managed sessions can transfer. Sign in again for expired sessions or credentials held only by an external CLI. |
| Channels | Check Telegram, Discord, Slack and Feishu credentials, allowed users and enabled states. Compatible settings carry over. Pair WhatsApp again. |
| Tools | Reinstall required Homebrew, pip and npm packages. Docker environments stay with the old app. |

For supported configurations, the tool can download missing Slack and Feishu plugins. Check internet access and confirm each channel is enabled after installation.

### Back up both apps

1. Use an account that can manage both apps and read their files. Save their settings securely. Wait for active tasks to finish, stop both apps in Market and wait for both to show **Stopped**.
2. In Files, **copy** the entire `Data/clawdbot/` and `Data/openclaw/` folders, including hidden files, into separate folders in a private dated location outside both apps. Protect the copies as you would a password.
3. Check that nothing was skipped. In the copies, verify that `clawdbot/config/agents/main/agent/openclaw-agent.sqlite` has a nonzero size and that you can read a known file from `openclaw/`. If access is denied or the copy is incomplete, stop and ask your administrator for help. Never create an empty database.
4. **Check free space.** Starting with Chart 3.0.3, the ZIP archive of `Data/clawdbot/config/` must be no larger than 5 GiB. The importer skips dependency caches and accepts up to 100,000 selected files totaling at most 5 GiB uncompressed. Caches can still count toward the ZIP size. Allow extra space for extraction and the rollback copy. Keep your own backups.

If you cancel after backing up and have not confirmed the transfer, start the original app in Market and leave the new one stopped.

### Use Lares

Use one migration method at a time. You can use Lares without installing a skill. The two apps can have the same name in Market, so use their app IDs. Start a new Lares chat, select a model that supports tool calls and send this message.

> Preview the data migration from clawdbot to openclaw using the guide in Olares Files.

If Lares cannot find the guide, give it the path `drive/Data/openclaw/migration/README.md`.

1. If Lares asks you to choose the apps, select `clawdbot` as the source and `openclaw` as the destination. Selecting the apps only sets the direction.
2. Lares should check the script’s SHA-256 against the destination app’s Market listing before generating a preview. Stop if the check fails or Lares suggests copying files manually.
3. The preview leaves both apps and profiles unchanged. On the confirmation card, check that the direction is `clawdbot` → `openclaw`. Review the downtime, credential transfer and profile replacement. If the direction is wrong or unclear, or you only want a preview, select **Cancel**, submit and wait for Lares to confirm cancellation.
4. To proceed, make sure you have backed up both apps. Select **Confirm migration** and submit within 10 minutes of the preview.

Lares handles your selection. The tool checks the plan without reading chat history and cannot independently verify a click. Each plan works once. A new preview replaces the previous plan for the same account and app pair.

If the card is missing, dismissed or expired, check the migration status first. Do not confirm in a text reply. If the transfer has not started, retry in a new chat and ask Lares to use `ask_user_question` to show the card after the preview. You can also use the interactive CLI below. If either app changes state or the transfer stops unexpectedly, check the status before requesting another preview.

### Use Olares CLI from a computer

On your computer, [install and sign in to Olares CLI](../developer/cli-install.md). Run `olares-cli profile whoami` to check the account. Extract the [migration tool](/skills/olares-agent-migration.zip) and open an interactive terminal in `olares-agent-migration/scripts`. For Chart 3.0.5, check the SHA-256 of `openclaw_transfer.py` against `MIGRATION_SHA256` on the OpenClaw page in Market. If verification fails, check your installed version and follow its Market instructions to get the matching script. Never skip verification. Use Python 3. On Windows, `python` may replace `python3`.

```bash
python3 migrate.py openclaw status
python3 migrate.py openclaw migrate
```

Check the preview and type `MIGRATE openclaw` within 10 minutes. Press Enter alone to cancel. Piped input and confirmation flags are unsupported. Stop if verification fails.

### Check the result

If another Olares operation holds a lock, the tool retries once. Wait for it to finish before trying again.

Wait for the command to finish successfully. Check for `IMPORTED` with `pending: False` and verify the new app is running. If you see `pending: True`, wait for the command to finish or follow the interruption steps below. The original stays stopped to prevent duplicate replies and scheduled jobs. Open `Data/openclaw/migration/result.json`. Check `history` and any `review` entries for reasons and suggested actions. Open a known chat, send a harmless test message and verify the model, files, skills, channel permissions and schedules.

**Check historical attachments.** If you already migrated, upgrade to Chart 3.0.5 without migrating again. Open an old chat where the assistant read an attachment and ask it to analyze the file again. With the default SSH sandbox, the assistant can reuse a previous `read` path in that chat to open the workspace copy. Original messages and tool records stay unchanged. If the read fails, use Files to find `imported-attachments` or its suffixed variant under `Data/openclaw/agent/live/workspace/` and give the assistant the file path relative to the workspace.

### If the transfer stops

Keep both apps and all migration files. Check both apps in Market. Ask Lares to check the transfer status or run `python3 migrate.py openclaw status`.

- **Preflight failed.** This attempt did not stop either app. Check your account, app sources, versions, script digest and chat database. If you have no history, you can start fresh.
- **Interruption or timeout.** The new app may still be importing data. Keep both apps and all migration files. Check connectivity, free space, and app status. Don't start a second migration in parallel. If you see `IMPORTED` with `pending: False`, verify the results. Wait for the previous command to end and the new app to finish starting. If the status is still `IMPORTED` with `pending: True`, repeat the same migration command to verify the receipt and finish cleanup. This does not import the data again.
- **Import rejected (`REJECTED`).** Check `Data/openclaw/migration/result.json`. If validation fails, the new app tries to restore its pre-migration data. If you see `previousFailure: native`, check `failedReason` first. Restoring that data does not mean the migration succeeded.
- **Starting over.** If the import was rejected before the new app switched profiles, fix the reported problem, upgrade the new app or restart it once, then check the status again. There is no automatic retry. Only when you see `FRESH` with `pending: False` should you back up both apps again and confirm a new migration in Lares or with the same CLI.
- **Repeated rejection or `Receipt mismatch`.** Stop retrying and keep all migration files. Share only the failed step and status with support. Keep archives, keys, and full logs private.

### Switch back or undo the transfer

**To use the original again**, back up recent changes, stop **OpenClaw** and start the original. No rollback is needed. Later changes do not sync between apps.

**To restore the pre-transfer profile in OpenClaw**, first back up its current data. Keep the original stopped. Choose one method.

- In Lares, request a preview with the message below. Review the destination and the effect of rollback on the card. Select **Confirm rollback** and submit within 10 minutes, or select **Cancel** to keep the current profile.
- In the CLI, run `python3 migrate.py openclaw rollback` and type `ROLLBACK openclaw` after checking the preview.

> Restore OpenClaw (openclaw) to its state before the transfer. Preview the rollback using the destination's Market instructions and show a native single-choice confirmation card. Wait for my selection.

Rollback restores only the agent profile. Sandbox packages, the Olares CLI login and Olares app settings stay unchanged. After the command succeeds with `ROLLED_BACK`, check that the new app is running and the original remains stopped. The imported profile is archived under `Data/openclaw/agent/rolled-back/`. Keep this archive. The tool blocks another import to protect it.

## Control file access

In Olares Settings, go to **Applications** > **OpenClaw** > **Manage environment variables**. Enable `ALLOW_HOME_DIR_ACCESS` or `ALLOW_EXTERNAL_DIR_ACCESS` only when needed and apply the change. Basic chat requires neither permission.

These permissions give the SSH sandbox read and write access to `/home/userdata/home/` and `/home/userdata/external/` respectively. Grant only what the task needs.

### Exchange a file with the sandbox

For a single file, open **Attachments** and select **Upload to sandbox**. Choose a non-sensitive CSV file up to 8 MiB. Click **Copy path**, paste the relative path (for example, `exchange/orders.csv`) into chat and ask the assistant to summarize the file in `exchange/result.csv`. Enter `result.csv` in the panel and click **Download**. The exchange folder is shared across chats.

To check Homebrew, ask the assistant to run `brew --version` in the SSH sandbox. The web terminal uses a separate environment. Install only trusted dependencies with Homebrew, pip, uv or npm.

## If the assistant does not reply

- Return to **Router** > **Default models**. If `default-chat` is unavailable, wait for the selected model to start or select a running model. Retry after **Callable** appears.
- If the web page asks for a token, check the chart version and reopen **OpenClaw** from Launchpad while signed in to Olares. Do not paste a token into chat.
- If chat works but the terminal returns `503`, sign in again. Ask your administrator to check whether the app's ingress can resolve and reach the app domain over HTTPS. Keep the terminal private.
