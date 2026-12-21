---
outline: [2, 3]
description: Set up OpenClaw with Router, personalize replies, connect messaging channels and configure web search.
head:
  - - meta
    - name: keywords
      content: "Olares, OpenClaw, Router, default-chat, SSH sandbox, web terminal"
app_version: "2.0.1"
doc_version: "4.2"
doc_updated: "2026-12-20"
---

# Set up OpenClaw on Olares (Chart 2.x)

OpenClaw can help you plan a purchase and adjust the quantities as your plans change. A fresh installation of Chart 2.0.1 uses the chat model you choose in Router. For a first chat in the Olares web interface, you can skip the setup wizard, Gateway Token and device approval steps in the [1.x guide](openclaw-1x.md).

:::tip
Already using 1.x? Read the upgrade section below and back up your data before upgrading.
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

1. In Market, search for **OpenClaw**. Check **Chart version** on the app page. The steps below use a fresh installation of Chart 2.0.1.
2. Click **Get**, then **Install**. Wait for OpenClaw to appear in Launchpad.
3. Open **OpenClaw** and go to **Chat**. Save **OpenClaw CLI** for configuration tasks.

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

Open **OpenClaw CLI** from Launchpad. Run each command separately.

```bash
openclaw config get agents.defaults.model.primary
openclaw config get agents.defaults.sandbox.backend
openclaw config validate
```

The first two commands should return `olares/default-chat` and `ssh`. The last command checks the configuration file. Use `openclaw onboard --classic` only if you intend to change the setup.

## Personalize OpenClaw

In **Chat**, ask OpenClaw to save a preference. For example:

> Call me Alex. Use short lists for shopping plans. Save this in USER.md, then tell me what changed.

Open **OpenClaw CLI** and run `cd ~/.openclaw/live/workspace && ls -l USER.md IDENTITY.md SOUL.md`. Read the relevant file with `cat USER.md`. Keep personal preferences in `USER.md`, the assistant's name in `IDENTITY.md` and its tone and boundaries in `SOUL.md`. If the change is missing, ask for the specific file to be updated. Start a new conversation to see whether the preference carries over.

## Configure optional features

Use **OpenClaw CLI** for these tasks. You can change one section at a time without repeating onboarding.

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

If a configuration change requires a Gateway restart, wait for active tasks to finish. Open **OpenClaw CLI** from Launchpad and run the following command.

```bash
openclaw gateway restart
```

The terminal and SSH sandbox stay open. Chat may disconnect briefly. When it reconnects, send a short message to check that OpenClaw responds.

## Give the assistant access to Olares (optional)

Open **OpenClaw CLI** in Launchpad. The app includes Olares CLI and 12 Olares skills. Check the version and list the skills.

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

## Upgrade from Chart 1.x

Before upgrading, back up `Data/clawdbot/` in Files to a location outside that folder. Save the app settings and old installer separately. Upgrade the main installation first, followed by each [clone](../manual/olares/market/clone-apps.md). Use each clone's own app ID for its data folder.

On first start, the app reads supported data from `config/` into `agent/live/`. An existing new profile skips the import. Check `migration/result.json`, chat history, channels, schedules and skills. Compatible enabled channels and jobs can resume immediately. New changes do not sync back to the old folder.

If import fails, keep the data and check `reason` in the report. Correct the issue and stop and start the app. Contact the maintainer for database errors or repeated failures. Do not delete app data or recreate clones. Before rolling back, back up new data and confirm a recovery plan that preserves instance IDs with the maintainer.

## Control file access

In Olares Settings, go to **Applications** > **OpenClaw** > **Manage environment variables**. Enable `ALLOW_HOME_DIR_ACCESS` or `ALLOW_EXTERNAL_DIR_ACCESS` only when needed and apply the change. Basic chat requires neither permission.

## If the assistant does not reply

- Return to **Router** > **Default models**. If `default-chat` is unavailable, wait for the selected model to start or select a running model. Retry after **Callable** appears.
- If the web page asks for a token, check the chart version and reopen **OpenClaw** from Launchpad while signed in to Olares. Do not paste a token into chat.
