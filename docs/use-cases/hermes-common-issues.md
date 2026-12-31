---
outline: [2, 3]
description: Check model and sandbox settings, edit the configuration file, and troubleshoot chat replies, web terminal errors, gateway restarts, Discord pairing, and Gateway API access in Hermes Agent.
head:
  - - meta
    - name: keywords
      content: Olares, Hermes Agent, troubleshooting, gateway, Gateway API, FAQ
app_version: "3.0.1"
doc_version: "1.1"
doc_updated: "2026-12-31"
---

# Hermes Agent common issues

This page provides solutions to common issues and answers to frequently asked questions about running Hermes Agent on Olares.

If your issue isn't listed here, see the [official Hermes Agent documentation](https://hermes-agent.nousresearch.com/docs/).

## Why isn't Hermes replying in a new chat?

If you're using **Default Chat**, check whether the model is available in Router.

1. Open Router, go to **Default models**, and find `default-chat`.
2. If the selected model is unavailable, wait for it to start or [select a running model](olares-router.md#choose-a-default-system-name). Changing `default-chat` affects all apps that use it.
3. When the status shows **Callable**, return to Hermes and resend your message.

## How do I check which model Hermes uses by default?

1. In a Hermes chat, expand the right sidebar, click **+**, and select **Terminal**.
2. Run the following command to check the default model.

   ```bash
   hermes config get model.default
   ```

3. If the command returns the default value, `default-chat`, open Router and go to **Default models**. Find `default-chat` to see which model it points to.

## Why does the web terminal return a 503 error?

If you can chat with Hermes but the web terminal returns a `503` error, sign out of Olares, sign back in, and reopen Hermes Agent from Launchpad.

If the error persists, ask your administrator to check whether the app's ingress service can resolve the app's domain name and reach it over HTTPS.

## Why can't Hermes use a tool I installed in the web terminal?

The web terminal and the sandbox where Hermes runs commands are separate environments. A tool you install in the web terminal may be unavailable in the sandbox.

1. In a Hermes chat, expand the right sidebar, click **+**, and select **Terminal**.
2. Check where Hermes runs commands.

   ```bash
   hermes config get terminal.backend
   ```

   Keep the default value, `ssh`, so Hermes runs commands in the sandbox.

3. Return to the chat and ask Hermes to check the tool in the sandbox. For example, to check Homebrew, send this message.

   > Run `brew --version` in your sandbox and show me the output.

4. Check the reply. If you see a Homebrew version number, Hermes can use Homebrew in the sandbox.

## How do I view and edit the Hermes configuration file?

1. In a Hermes chat, expand the right sidebar, click **+**, and select **Terminal**.
2. Run `hermes config path` to find the configuration file.
3. Open the file at that path to review the settings.
4. To make changes, back up the file first. Then run `hermes config edit` to edit and save the settings.
5. Run `hermes config check` to validate the configuration. If it reports any issues, correct them and run the check again.

## How do I restart the Hermes gateway?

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

## What if I receive a pairing code in Discord?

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

## Why is the Gateway API unavailable after I set the API key?

The Gateway API is off by default. Setting a key alone doesn't enable it. If you used **Hermes Agent (Legacy)**, its `HERMES_API_SERVER_KEY` setting doesn't apply to the new app.

1. In Olares Settings, go to **Applications** > **Hermes Agent** > **Manage environment variables**.
2. Make sure `GATEWAY_CHAT_KEY` contains 64 random hexadecimal characters and `API_SERVER_ENABLED` is `true`. If you need to change either setting, follow [Enable the Gateway API](hermes.md#step-1-enable-the-gateway-api).
3. Make sure your client uses the same key you set for `GATEWAY_CHAT_KEY`.
