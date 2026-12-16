---
outline: [2, 3]
description: Set up Suparagent on Olares with Router models, configure agent tools and engines, and back up your data before uninstalling.
head:
  - - meta
    - name: keywords
      content: "Olares, Suparagent, Olares Router, default-chat, Claude Code, AI agents, configuration"
app_version: "0.0.13"
doc_version: "1.0"
doc_updated: "2026-12-16"
---

# Set up Suparagent on Olares

Suparagent lets you create AI agents with their own instructions, files, and memory. A team lead can delegate tasks to other agents and collect their results.

## Install Suparagent

Suparagent requires an AMD64 device running Olares 1.12.7 or later. Internet access is needed to download Claude Code on first startup.

1. Open Market, find Suparagent, and start the installation.
2. Set **OWNER_PASSPHRASE** to at least 10 characters and complete the installation.
3. Open Suparagent and sign in with that passphrase.

Local file and command tools are enabled by default. Change `LOCAL_TOOLS_ENABLED` in [Olares application environment variables](../manual/olares/settings/manage-app-env.md#edit-an-application-specific-variable).

## Choose a model

:::info Local or cloud models
Suparagent uses Router's `default-chat`. Choose a local or cloud model in Router to control where inference runs.
:::

1. In [Router's **Default models** > **Chat**](olares-router.md#choose-a-default-system-name), select a model that supports tool calls and wait for **Callable**.
2. In Suparagent, open **Settings** > **Engines** and check that **OpenAI-compatible** and **Claude** show **Ready**. If **OpenAI-compatible** has no Router connection, [configure it manually](#connect-to-router-manually).

## Set up a team

:::info Claude on Olares
The **Claude** engine uses Claude Code to delegate tasks. Its **Sonnet**, **Opus**, and **Haiku** options all use Router's `default-chat`, with no separate Anthropic sign-in needed.
:::

1. Click **+** beside **Agents**. Under **Basics**, enter a member's name and instructions. Under **Model & behavior**, select **OpenAI-compatible**, then **Save**. Repeat for other members.
2. Create another agent named `Coordinator`. Give it instructions for assigning work and select **Claude** under **Model & behavior**.
3. In the same tab, enable **Team lead (Chief of Staff)**, select its members, and click **Save**.
4. Click **+** beside `Coordinator`. In the model selector below the message box, select **Claude** > **Sonnet**, then send your task.
5. Open **Team & Rooms** > **Team coordination** > **Work** to see assigned tasks. The lead continues the conversation when members return their results.

For more on agent roles and collaboration, see [Agents, teams, and rooms](https://suparagent.ai/docs/agents-teams-rooms/) in the Suparagent documentation.

## Connect to Router manually

Use this when automatic setup has not connected **OpenAI-compatible** to Router.

1. Copy Router's browser address, keep only the scheme and domain, and append `/v1`:

   ```text
   https://<router-host>/v1
   ```

2. Open **Settings** > **Engines** > **OpenAI-compatible** and enter:

   | Field | Value |
   | --- | --- |
   | **Base URL** | The complete URL above |
   | **Default model** | `default-chat` |
   | **API key** | Leave empty for this in-Olares connection |

3. Click **Save engine**, check for **Ready**, and select the engine for your agent.

To remove a previously saved API key, use **Forget settings** before entering these values. Leaving the key field blank retains an existing key for the same URL.

## FAQs

### Why does the agent reply without assigning work?

A conversation showing **chat only** uses **OpenAI-compatible**, which cannot delegate tasks. Select **Claude** > **Sonnet** in that conversation and resend the task.

### Why does a short message trigger “Prompt is too long”?

The request also includes agent instructions and tool definitions. [Adjust the model engine's context length](llm-base-apps.md#change-context-length-or-gpu-memory-usage) to fit both the input and maximum output, within available memory.

### What should I do when a request returns 503 while the model is loading?

Check which model Router uses under **Default models** > **Chat**, and wait for that model to show **Callable**. Changing its context length can trigger a reload. If loading does not finish, check the model logs for GPU memory errors.

### What should I do when a request returns 421 with an Olares page?

Router may still be installing or restarting. Wait until you can open Router, then resend the task.

## Before uninstalling

:::warning
Uninstalling deletes Suparagent's PostgreSQL database even when you keep application files.
:::

Ask an administrator to back up both the database and **Application** > **Data** > **suparagent** in Olares Files, including `.suparagent/token.key`. Suparagent's built-in backup does not include PostgreSQL.
