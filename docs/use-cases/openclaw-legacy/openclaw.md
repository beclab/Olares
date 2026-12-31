---
outline: [2, 3]
title: Set up OpenClaw (Legacy) on Olares
description: Run OpenClaw (Legacy) on Olares as a self-hosted personal AI agent. Connect Discord or Slack while keeping the assistant and its data on your device.
head:
  - - meta
    - name: keywords
      content: Olares, OpenClaw, self-hosted ai agent, personal ai agent, local ai agent, openclaw on olares
app_version: "1.0.57"
doc_version: "3.2"
doc_updated: "2026-11-18"
---

# Set up OpenClaw (Legacy) on Olares

:::info
This guide covers the original **OpenClaw** app (`clawdbot`) on Olares 1.12.7 or later. The [new OpenClaw](../openclaw.md) installs separately. To keep using your existing chats and settings in the new app, [migrate your data](../openclaw-migration.md). For Olares 1.12.6, use the [earlier setup guide](../openclaw-1.12.6.md).
:::

OpenClaw is a personal AI assistant that is designed to run on your local device. It connects directly to messaging apps like Discord and Slack, and allows you to interact with it right in the app.

It acts as an "always-on" operator that can execute real tasks, such as searching and sending documents, managing calendars, or browsing web pages.

## Learning objectives

In this guide, you will learn how to:
- Install and initialize the OpenClaw environment.
- Integrate OpenClaw with channels like Discord.
- Optional: Enable the web search capability.
- Manage skills and plugins.
- Manage Olares with your OpenClaw agent.
- Optional: Enable the sandbox for secure code execution.

## Prerequisites

Before you begin, you need:

- Discord account: Required to create the bot application.
- Discord server: A server where you have permissions to add bots.
- The following model:

  | Model type | Model | How to get it |
  | :--- | :--- | :--- |
  | Chat | [Glimmer 1.5 NVFP4 (Basalt)](https://www.olares.com/market/app/market.olares/basaltmuseglimmer15nvfp4) | Install from Market |

  :::tip Model provider
  This tutorial uses Glimmer 1.5 NVFP4 (Basalt) through Router's OpenAI-compatible API. If you use a different provider or local proxy, see the [OpenClaw documentation on custom providers](https://docs.openclaw.ai/concepts/model-providers#providers-via-models-providers-custom%2Fbase-url).
  :::

## Upgrade notes

If you are upgrading an existing OpenClaw installation, review the version-specific changes and troubleshooting steps before proceeding. For more information, see [Upgrade OpenClaw](../openclaw-upgrade.md).

## Install OpenClaw

1. Open Market, search for "OpenClaw", and select **OpenClaw (Legacy)**.

    ![Search for OpenClaw from Market](/images/manual/use-cases/find-openclaw1.png#bordered){width=90%}

2. Click **Get**, and then click **Install**. When the installation finishes, two shortcuts appear in the Launchpad:
    - **OpenClaw CLI**: The command line interface
    - **Control UI**: The graphical dashboard

    ![OpenClaw entry points](/images/manual/use-cases/openclaw-entry-points1.png#bordered){width=30%}

:::tip Run multiple OpenClaw agents
Olares supports app cloning. If you want to run multiple independent AI agents for different tasks, you can clone the OpenClaw app. For more information, see [Clone applications](../../manual/olares/market/clone-apps.md).
:::

## Initialize OpenClaw

Run a quick setup for the agent.

### Step 1: Get model connection details

This tutorial uses Glimmer 1.5 NVFP4 (Basalt), a tool-capable model available from Market.

:::tip
OpenClaw requires a large "context window" (that is the AI's short-term memory) to handle complex tasks without forgetting your previous instructions. If you are using local models, it is recommended to select a model that natively supports a context window of at least 64K tokens.
:::

1. Open Router from Launchpad. On **Default models**, set Glimmer 1.5 NVFP4 (Basalt) as the default chat model and wait until `default-chat` shows **Callable**.
2. <!--@include: ../../reusables/ai-service-connections.md#router-openai-base-url-->

### Step 2: Run onboarding wizard

Set up OpenClaw using the step-by-step interactive wizard.

1. Open the OpenClaw CLI app from the Launchpad.
2. Enter the following command to start the interactive onboarding wizard:

    ```bash
    openclaw onboard --classic
    ```

    :::tip Do not run `openclaw onboard`
    Do not run `openclaw onboard` on its own. It launches a conversational TUI that requires an API key configured in the environment variables. Since no API key is configured there, this path is unusable. For the interactive wizard, use `openclaw onboard --classic` instead.

    If you accidentally entered the TUI, type `/quit` and press **Enter** to exit.
    :::

3. The wizard guides you through a series of steps. Use the arrow keys to navigate and press **Enter** to confirm.

    :::tip Note on configurations
    To get you started quickly, this tutorial skips several advanced settings in the wizard. You can configure or modify them later.
    :::

    :::info API key required by OpenClaw
    Enter `olares` in the API key field, even though the prompt says it can be left blank. OpenClaw 2026.11.3 requires a non-empty value for this connection.

    If the live completion test reports `No API key found for provider "router"`, select **Fix model/auth setup**, enter `olares`, and retry.
    :::

    | Settings   | Option   |
    |:-----------|:---------|
    | Personal-by-default acknowledgment | Select **Yes**.  |
    | Help make OpenClaw better   | Select as needed.   |
    | <nobr>Setup mode</nobr>   | Select **QuickStart**.   |
    | Model/auth provider | Select **Custom Provider**. |
    | API Base URL | Paste the Router Base URL from Step 1, including `/v1`. |
    | How do you want to provide this API key? | Select **Paste API key now** if this prompt appears. |
    | API Key (leave blank if not required) | Enter `olares`. |
    | Endpoint compatibility | Select **OpenAI-compatible**. |
    | Model ID | Enter `default-chat`. The wizard may verify the endpoint before continuing. |
    | Endpoint ID | Enter `router`. The model reference is `router/default-chat`. |
    | Model alias (optional) | Leave blank. |
    | Does this model support image input? | If prompted, select **Yes** for Glimmer 1.5 NVFP4 (Basalt). For another model, check its capabilities in Router. |
    | Test AI access now with a live completion | Select **Yes**.<br>The message `AI access works` indicates that OpenClaw can successfully connect to the model. |
    | Remaining settings (channels, search provider,<br>and skill dependencies) | Select **Skip for now**.<br>You can configure them later. |

    Once you complete the onboarding wizard, OpenClaw opens the Terminal User Interface (TUI) automatically.

    :::tip If the TUI opened by onboarding reports HTTP 403
    In OpenClaw 2026.9.6, the wizard can open the TUI using the container's LAN address. With the Olares proxy configuration, this connection can fail with `proxy_attribution_required` even though the model is configured correctly.

    Enter `/quit` to leave that TUI, then run `openclaw tui` in the same OpenClaw CLI terminal. Check that the heading shows `ws://127.0.0.1:18789`. This local connection uses the existing configuration and credentials. For this specific error on the onboarding path, you do not need to add `gateway.remote.edgeAuth` or change the mobile Gateway URL.
    :::

    ![OpenClaw TUI after setup](/images/manual/use-cases/router-client-connect-openclaw.png#bordered)

4. Type `/quit` and press **Enter** to exit.

    <!--![OpenClaw TUI first chat](/images/manual/use-cases/openclaw-tui-firstchat.png#bordered)-->

5. Keep the OpenClaw CLI window open. You need it in the next step.

### Step 3: Pair device

Connect the Control UI to the OpenClaw CLI to use the graphical dashboard.

<Tabs>
<template #(Recommended)-Pair-device-automatically>

1. Open the Control UI app from the Launchpad. The **OpenClaw Gateway Dashboard** opens.

    The `Auth required` error appears. This is expected and means you have not provided your access token yet.

    ![Gateway dashboard](/images/manual/use-cases/gateway-dashboard5.png#bordered)

2. Locate the **Paste the token from** line, and then copy the provided command `openclaw gateway auth-token --show`.
3. Return to the OpenClaw CLI window, run the copied command, and then copy the access token displayed.
4. Go to the OpenClaw Gateway Dashboard, locate the **Gateway Token** field, paste the copied access token, and then click **Connect**.

    The `Device pairing required` error appears. This is expected and means the device connection is waiting for approval.

    ![Device pairing required](/images/manual/use-cases/gateway-device-pairing-required2.png#bordered)

5. In the `Device pairing required` error message, locate the `Approve this request:` line, and then copy the command shown under it.
6. Return to the OpenClaw CLI window, and then run the copied command to authorize the Control UI.

    :::tip Note on timeout errors
    The approval command has a short time limit. If you receive an `unknown requestId` error, the request has expired. Refresh the Control UI, copy the newly generated command, and then run it in OpenClaw CLI again.

    ```text
    [openclaw] The CLI command failed.
    [openclaw] Reason: unknown requestId
    ```
    :::

7. When the terminal displays the approval message, return to the Control UI. You will be logged in and directed to the **Home** page automatically. For example,

    ```text
    Approved 005748253152b66dc0f5f6a801f35617db043f107972f259630a6bd098d5f790 (82e0f4ac-ed44-477e-8c6c-c3d2f4eeedaf)
    ```

    ![Health OK](/images/manual/use-cases/openclaw-connected5.png#bordered)
</template>
<template #(Optional)-Pair-device-manually>

:::tip When to use manual pairing
The quick setup in the automatic device pairing section approves the most recent pairing request. If you have multiple pending requests and need to manually select which device to approve, follow the steps in this section instead.
:::

1. Open the Control UI app from the Launchpad. The **OpenClaw Gateway Dashboard** opens.

    The `Auth required` error appears. This is expected and means you have not provided your access token yet.

    ![Gateway dashboard](/images/manual/use-cases/gateway-dashboard5.png#bordered)

2. Locate the **Paste the token from** line, and then copy the provided command `openclaw gateway auth-token --show`.
3. Return to the OpenClaw CLI window, run the copied command, and then copy the access token displayed.
4. Go to the OpenClaw Gateway Dashboard, locate the **Gateway Token** field, paste the copied access token, and then click **Connect**.

    The `Device pairing required` error appears. This is expected and means the device connection is waiting for approval.

    ![Device pairing required](/images/manual/use-cases/gateway-device-pairing-required2.png#bordered)

5. Return to the OpenClaw CLI window and run the following command:
    ```bash
    openclaw devices list
    ```
6. In the **Pending** table, find the **Request** ID associated with your current device.

    :::info
    The Request ID has a time limit. If the authorization fails, re-run `openclaw devices list` to obtain a new valid ID.
    :::

    ![View pending device request](/images/manual/use-cases/pending-request.png#bordered)

7. Authorize the device by entering the following command:

    ```bash
    openclaw devices approve {RequestID}
    ```

8. When the terminal displays the approval message, return to the Control UI. You will be logged in and directed to the **Home** page by default.

    ![Health OK](/images/manual/use-cases/openclaw-connected5.png#bordered)
</template>
</Tabs>

### Step 4: Personalize OpenClaw

To make your OpenClaw bot more personalized, it is highly recommended to complete the persona setup process.

This process establishes the agent's identity, behavioral boundaries, and long-term memory through persona files. These files keep your agent's behavior consistent across all platforms and channels.

1. In the chat area, ensure your model is selected.

   The indicator in the bottom-right corner (for example, `default-chat · Off`) shows the current model and reasoning status. `Off` means reasoning is disabled, not that the model is unavailable.

2. (Optional) Enable reasoning.

   By default, reasoning is off for faster responses. To enable or adjust it, drag the **Effort** slider to an appropriate position between **Faster** and **Smarter**.

   ![Model selection panel](/images/manual/use-cases/openclaw-enable-model1.png#bordered)

3. Type and send a simple message to start. For example:

    ```text
    Wake up please!
    ```
4. The agent responds and starts interviewing you. You can establish rules, personality traits, and preferences. For example:

    ```text
    - Call me Bella. I like simple language without technical jargon and
    concise bulleted answers.
    - You are John, a witty assistant who uses emojis.
    - Never access my calendar without asking first, and never execute any
    financial operations.
    ```

5. As you chat with the agent, the agent writes your preferences to its core persona files, such as `IDENTITY.md`, `USER.md`, and `SOUL.md`.
6. (Optional) If the agent fails to update the persona files, explicitly instruct it to do so in the chat.

    If the issue persists, resolve it using one of the following methods:
    - **Check the context window**: [Read the configured context size in Router](/use-cases/llm-base-apps.md#view-model-details-in-router). In Files, open **Data** > **clawdbot** > **config** > **openclaw.json** and set `contextWindow` to a value supported by the engine. For example, if **Engine args** shows `-c 104448`, use no more than `104448`.

        :::tip
        Changing `contextWindow` in OpenClaw does not increase the engine's context capacity. If you need a larger context, first configure the engine in Router for a value that the model and hardware support, then update the client.
        :::

    - **Change the model**: Switch to a model with better tool-calling and instruction-following capabilities.

7. Continue the conversation until the agent gathers enough information.
8. Verify that the persona files were successfully updated:

    a. Open the Files app from the Launchpad.

    b. Go to **Data** > **clawdbot** > **config** > **workspace**.

    c. Check the modified time of the `.md` files to identify which ones were recently updated, such as `USER.md`, `IDENTITY.md`, and `SOUL.md`.

    ![Persona files generated by OpenClaw](/images/manual/use-cases/openclaw-persona-files2.png#bordered)

    d. (Optional) Download a file to view it in a supported text editor, and verify that it contains your newly established rules, such as your name, language style, and restrictions.

    e. If the temporary `BOOTSTRAP.md` file exists, delete it.

    :::tip Modify persona settings
    To change these settings in the future, use one of the following methods:
    - Ask the agent in the chat to update its rules.
    - Download the `.md` files from this folder, edit them in a text editor, and re-upload them to overwrite the old ones.
    :::

## Next steps

1. [Integrate with Discord](openclaw-integration.md) to chat with your agent remotely.
2. [Enable web search](openclaw-web-access.md) to give your agent access to the live internet information.
3. [Install skills and plugins](openclaw-skills.md) to enhance your agent's capabilities.
4. [Connect using OpenClaw mobile clients](../openclaw-mobile.md) using QR or manual pairing over LarePass VPN.

## Troubleshooting and FAQs

Find solutions to common errors and behavioral issues in [Common issues](openclaw-common-issues.md).

## Learn more

- [How do I create a server in Discord](https://support.discord.com/hc/en-us/articles/204849977-How-do-I-create-a-server)
