---
outline: [2, 3]
title: OpenClaw common issues
description: Check OpenClaw settings, troubleshoot chat, sandbox tools, and device connections, and restart the Gateway on Olares.
head:
  - - meta
    - name: keywords
      content: Olares, OpenClaw, troubleshooting, Router, Gateway, terminal, FAQ
app_version: "3.0.2"
doc_version: "1.0"
doc_updated: "2026-12-31"
---

# OpenClaw common issues

This page provides solutions to common issues and answers to frequently asked questions about running OpenClaw on Olares.

If you use **OpenClaw (Legacy)**, see [OpenClaw (Legacy) common issues](openclaw-legacy/openclaw-common-issues.md).

## Why isn't OpenClaw replying in chat?

If OpenClaw uses Router's default chat model, check whether the model is available.

1. Open Router from Launchpad, go to **Default models**, and find `default-chat`.
2. If the selected model is unavailable, wait for it to start or ask an administrator to [select a running model](olares-router.md#choose-a-default-system-name). Changing `default-chat` affects all apps that use it.
3. When the status shows **Callable**, return to OpenClaw and resend your message.

If the conversation exceeds the model's context window, start a new session with a shorter request or choose a model with a [larger context window](olares-router.md#check-the-context-length).

## How do I check my model and sandbox settings?

If OpenClaw uses an unexpected model or can't run a command, open **OpenClaw CLI (SSH)** from Launchpad and run the following commands one at a time.

1. Check which model OpenClaw uses by default. On a fresh installation, `olares/default-chat` refers to the model selected for `default-chat` in Router.

   ```bash
   openclaw config get agents.defaults.model.primary
   ```

2. Check how OpenClaw runs commands. The default sandbox backend on Olares is `ssh`.

   ```bash
   openclaw config get agents.defaults.sandbox.backend
   ```

3. Check the configuration file for errors.

   ```bash
   openclaw config validate
   ```

## Why can't OpenClaw use a tool in chat?

The sandbox controls which tools OpenClaw can use. Starting with chart 3.0.2, the default settings allow `web_search`, `web_fetch`, `memory_search`, and `memory_get`. Upgrading preserves custom permissions.

1. Open **OpenClaw CLI (SSH)** from Launchpad and check the sandbox permissions.

   ```bash
   openclaw sandbox explain
   ```

2. Look for the tool ID in the output.

   - If it's under `deny`, adding it to `allow` won't override the restriction.
   - If it's missing from both lists, [allow the tool in the sandbox](openclaw-sandbox-tools.md#allow-a-tool-in-the-sandbox).
   - If it's already allowed, check that the model supports the tool and that you've set it up. For example, `web_search` needs a [search provider](openclaw-web-access.md).

## Why does OpenClaw ask for a Gateway token?

When you open the new OpenClaw app from Launchpad, it uses your Olares account to connect to the Gateway automatically.

In Market, open the app's details page and check **Chart version**.

- **Chart 3.x.x**: Make sure you're signed in to Olares, then reopen **OpenClaw** from Launchpad. Don't paste a token into chat.
- **Chart 1.x.x or 2.x.x**: Follow the [device pairing instructions for the legacy app](openclaw-legacy/openclaw.md#step-3-pair-device).

## Why can I connect in a browser but not in the mobile app?

When you open OpenClaw from Launchpad, the Gateway uses your Olares sign-in. A mobile client may require a different connection method. The [mobile pairing instructions](openclaw-mobile.md) apply to OpenClaw (Legacy). Don't change Gateway authentication or expose the Gateway port to follow those steps with the new app.

## Why does OpenClaw CLI (SSH) return a 503 error?

If chat works but the terminal returns a `503` error, sign out of Olares, sign back in, and reopen **OpenClaw CLI (SSH)** from Launchpad.

If the error persists, ask your administrator to check whether the app's ingress service can resolve the app's domain name and reach it over HTTPS.

## How do I restart the OpenClaw Gateway?

Some configuration changes require a Gateway restart. Chat may disconnect briefly, but the terminal and SSH sandbox stay open.

1. Wait for active tasks to finish, then open **OpenClaw CLI (SSH)** from Launchpad.
2. Run the following command.

   ```bash
   openclaw gateway restart
   ```

3. Return to **OpenClaw**. When the status shows **Connected**, send a message to check that OpenClaw replies.
