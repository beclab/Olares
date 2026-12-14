---
outline: [2, 3]
description: Set up Rerun on Olares, sign in with an email code, and open your first workspace with its browser engine.
head:
  - - meta
    - name: keywords
      content: "Olares, Rerun, Supabase, email sign-in, browser engine"
app_version: "0.1.23"
doc_version: "1.11"
doc_updated: "2026-12-14"
---

# Open your first Rerun workspace on Olares

Rerun pairs an AI coworker with a browser and persistent files. You can install it on the same local Supabase instance that your other Olares apps already use.

## Learning objectives

- Install Rerun with its local database and email sign-in service.
- Sign in and open the workspace attached to your browser engine.

## Prepare email sign-in

Use an **amd64** Olares device and configure outgoing email (SMTP) for the current Olares user. Rerun uses this sender and its security setting to deliver sign-in codes. Supabase keeps its own email templates.

Use the existing local **Supabase** Market app (0.0.15 or later) under the same user. Rerun connects through the session pool port that Supabase publishes on your Olares device. The installer creates a separate database inside that instance. Rerun has its own accounts and file volume. You can use the same email address in another app and sign in to each independently.

## Get the Supabase service role key

As an administrator, copy the existing `SERVICE_ROLE_KEY` (`service_role`). Reading it leaves other apps’ keys unchanged. This key can bypass row-level security. Keep it in your private terminal and the installation form.

Choose one of the following methods. Paste the value into `SUPABASE_SECRET_KEY` in the Rerun installation form. Keep it out of chat and screenshots.

### Ask Lares for a command

If you have the Olares CLI installed, copy this prompt into Lares.

> Find the running pod that contains the studio container for my local Supabase Market app. Give me a read-only Olares CLI command with the actual namespace and pod name to print only SERVICE_ROLE_KEY from /runtime/keys.env. Do not run the command, read the key, or display its value in chat.

Review the command and run it in your local administrator terminal. If you do not have the CLI, use Control Hub.

### Use Control Hub

1. Open **Control Hub** and select **Browse**. Choose the Supabase namespace, such as `supabase-one` for the user `one`.
2. Under **Deployments**, select `supabase` and open **Pods**. Select the running pod whose name starts with `supabase-`.
3. Open the terminal for the `studio` container and run the following command.

   ```sh
   . /runtime/keys.env && printenv SERVICE_ROLE_KEY
   ```

### Use the Olares CLI

Replace `USER` with the Olares username that owns Supabase. Run the first command and find the running `supabase-…` pod that contains the `studio` container. Replace `POD` in the second command with its full name.

```sh
olares-cli cluster pod list -n supabase-USER
olares-cli cluster pod exec supabase-USER/POD -c studio -- sh -ec '. /runtime/keys.env && printenv SERVICE_ROLE_KEY'
```

## Install and sign in

1. As an administrator, open **Rerun** in **Market** and click **Install**. Paste the service role key into `SUPABASE_SECRET_KEY`. The installer finds local Supabase and initializes a private database. Wait until Rerun is running.
2. Open **Rerun** from the Olares desktop. Enter your email address and select **Continue with email**.
3. Open the sign-in email and enter its six-digit code on the same page. If the email has not arrived, check your spam folder and the outgoing email settings of your Olares user.

## Open your workspace and test chat

After Rerun verifies your code, it opens **My workspace** automatically. Your first workspace includes one browser engine.

Keep **Default · Rerun** selected and send “What is 46 + 37? Reply with just the number.” You should receive **83**. Rerun uses `default-chat` in Olares Router. You do not need an OpenRouter API key. If you get no reply, check that Router has a working default chat model.

## Check your workspace after a restart

To check persistence, wait for active tasks to finish before restarting Rerun in Market. Once the app is running again, reopen it from the desktop. If your session is still valid, you can return directly to the same workspace and find your chat history and files.

## Storage and backups

The Kubernetes Secret `rerun-installer` retains the shared service role key. Only the database initializer reads it when Kubernetes recreates the web pod. Running services use credentials specific to Rerun.

Supabase hosts the private database. Workspace files and browser engine data each use a separate 8 GiB persistent volume. Back up the private database, both volumes, and the Rerun installation secrets together. Restrict access to the backups.
