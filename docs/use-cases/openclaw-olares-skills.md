---
outline: [2, 3]
title: Manage Olares with OpenClaw
description: Authorize OpenClaw to manage your Olares device, check app memory usage in chat, and revoke access to your account.
head:
  - - meta
    - name: keywords
      content: Olares, OpenClaw, Olares CLI, Olares skills, device management, memory usage
app_version: "3.0.2"
doc_version: "1.0"
doc_updated: "2026-12-31"
---

# Manage Olares with OpenClaw

You can manage your Olares device directly in chat. OpenClaw uses the built-in Olares skills and Olares CLI to carry out your requests, such as managing files, checking app status, or monitoring resource usage.

## Learning objectives

- Authorize OpenClaw to manage your Olares device.
- Revoke access when you no longer need it.

## Prerequisites

- Olares 1.12.8 or later.
- [OpenClaw](openclaw.md#install-openclaw) installed and ready for [browser chat](openclaw.md#chat-with-openclaw) with a model that supports tool calls.
- Your Olares ID and password.

## Authorize OpenClaw to manage Olares

You can chat with OpenClaw without signing in to Olares CLI. To let OpenClaw manage your device, sign in from its terminal. You stay signed in when OpenClaw restarts.

1. Open **OpenClaw CLI (SSH)** from Launchpad.
2. Log in using the following command. Replace `laresprime@olares.com` with your Olares ID.

   ```bash
   olares-cli profile login --olares-id laresprime@olares.com
   ```

   :::warning
   OpenClaw and scripts in its sandbox can use your account's permissions. Sign in with an account that has only the permissions needed for your tasks.
   :::

3. Enter your password in the terminal. If prompted, enter your verification code there too.
4. Run the following command and verify that the Olares ID and role match the account you want OpenClaw to use.

   ```bash
   olares-cli profile whoami
   ```

5. Open **OpenClaw** from Launchpad, click **New session**, and tell OpenClaw what you need. For example, you can ask which apps are using the most memory.

   ```text
   Which apps are running on my Olares device right now, and how much
   memory is each one using? List them from highest to lowest.
   ```

## Revoke OpenClaw's access to your Olares account

In **OpenClaw CLI (SSH)**, run the following command to remove the profile and its stored token from the sandbox. Replace `laresprime@olares.com` with the Olares ID you used to log in.

```bash
olares-cli profile remove laresprime@olares.com
```

## Learn more

- [Olares CLI overview](../developer/cli-overview.md): Learn how AI agents can manage your Olares device.
