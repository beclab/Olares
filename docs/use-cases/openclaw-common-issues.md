---
outline: [2, 3]
title: OpenClaw common issues
description: Troubleshoot missing replies, Gateway token prompts, and terminal errors in OpenClaw on Olares. Learn how to restart the OpenClaw Gateway.
head:
  - - meta
    - name: keywords
      content: Olares, OpenClaw, troubleshooting, Router, Gateway, terminal, FAQ
app_version: "3.0.0"
doc_version: "1.0"
doc_updated: "2026-12-30"
---

# OpenClaw common issues

This page provides solutions to common issues and answers to frequently asked questions about running OpenClaw on Olares.

If you use **OpenClaw (Legacy)**, see [OpenClaw (Legacy) common issues](openclaw-legacy/openclaw-common-issues.md).

## Why isn't OpenClaw replying in chat?

If OpenClaw uses Router's default chat model, check whether the model is available.

1. Open Router from Launchpad, go to **Default models**, and find `default-chat`.
2. If the selected model is unavailable, wait for it to start or ask an administrator to [select a running model](olares-router.md#choose-a-default-system-name). Changing `default-chat` affects all apps that use it.
3. When the status shows **Callable**, return to OpenClaw and resend your message.

## Why does OpenClaw ask for a Gateway token?

When you open the new OpenClaw app from Launchpad, it uses your Olares account to connect to the Gateway automatically.

In Market, open the app's details page and check **Chart version**.

- **Chart 3.x.x**: Make sure you're signed in to Olares, then reopen **OpenClaw** from Launchpad. Don't paste a token into chat.
- **Chart 1.x.x or 2.x.x**: Follow the [device pairing instructions for the legacy app](openclaw-legacy/openclaw.md#step-3-pair-device).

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
