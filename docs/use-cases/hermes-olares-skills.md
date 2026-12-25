---
outline: [2, 3]
description: Sign in to Olares CLI from Hermes Agent, check device resources in chat, and revoke access to your account.
head:
  - - meta
    - name: keywords
      content: Olares, Hermes Agent, Olares CLI, Olares skills, device management
app_version: "1.0.4"
doc_version: "1.0"
doc_updated: "2026-12-25"
---

# Manage Olares with Hermes Agent

You can manage your Olares device directly in chat. Hermes uses the built-in Olares skills and Olares CLI to carry out your requests, such as managing files, checking app status, or monitoring resource usage.

## Learning objectives

- Authorize Hermes Agent to manage your Olares device.
- Revoke access when you no longer need it.

## Prerequisites

- [Hermes Agent installed on Olares](hermes.md#install-hermes-agent).
- Your Olares ID and password.

## Authorize Hermes Agent to manage Olares

1. In a chat, expand the right sidebar, click **+**, and select **Terminal**.
2. Log in using the following command. Replace `laresprime@olares.com` with your Olares ID.

   ```bash
   olares-cli profile login --olares-id laresprime@olares.com
   ```

   :::warning
   Hermes and scripts in its sandbox can use your account's permissions. Sign in with an account that has only the permissions needed for your tasks.
   :::

3. Enter your password in the terminal. If prompted, enter your verification code there too.
4. Run the following command and verify that the Olares ID and role match the account you want Hermes to use.

   ```bash
   olares-cli profile whoami
   ```

5. Return to the chat and tell Hermes what you need. For example, you can ask about GPU memory before starting another local model.

   ```text
   How much GPU memory is in use on my Olares device,
   and how much is still available?
   ```

## Revoke Hermes Agent's access to your Olares account

In the Hermes terminal, run the following command to remove the profile and its stored token from the sandbox. Replace `laresprime@olares.com` with the Olares ID you used to log in.

```bash
olares-cli profile remove laresprime@olares.com
```

## Learn more

- [Olares CLI overview](../developer/cli-overview.md): Learn how AI agents can manage your Olares device.
