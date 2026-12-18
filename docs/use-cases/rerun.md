---
outline: [2, 3]
description: Set up Rerun on Olares with Supabase, SMTP, and Olares Router. Sign in by email and check the default chat model.
head:
  - - meta
    - name: keywords
      content: "Olares, Rerun, Supabase, SMTP, email verification code, AI workspace"
app_version: "0.1.25"
doc_version: "1.17"
doc_updated: "2026-12-18"
---

# Install and use Rerun on Olares

Rerun gives your AI coworkers a workspace with a built-in browser and persistent file storage. On Olares, Rerun stores workspace data in Supabase, sends sign-in codes through SMTP, and uses the default chat model in Olares Router.

## Prerequisites

- An AMD64 device running Olares 1.12.7 or later.
- [Supabase](supabase.md#install-supabase) 0.0.15 or later installed and running under your Olares account.
- [SMTP configured for outgoing email](../manual/configure-smtp.md) so Rerun can send sign-in codes.
- [Olares Router](olares-router.md#choose-a-default-system-name) 1.0.0 or later with the default chat model marked as `Callable`.

## Get the Supabase service role key

Use Control Hub or Olares CLI to copy the Supabase `SERVICE_ROLE_KEY` for installation.

:::warning
The service role key grants elevated privileges. Paste it only into the Rerun installer. Never share it in chat or screenshots.
:::

<tabs>
<template #Control-Hub>

1. In Control Hub, click **Browse**. Under your username, select the entry that starts with `supabase-`, such as `supabase-laresprime`.
2. Expand **Deployments** > **supabase** and select a running Pod.
3. Under **Containers**, click <i class="material-symbols-outlined">terminal</i> next to `studio` to open the terminal.

   ![Supabase Pod and the studio terminal icon in Control Hub](/images/manual/use-cases/rerun-studio-terminal.png#bordered)

4. Run this command to display the key:

   ```bash
   . /runtime/keys.env && printf '%s\n' "$SERVICE_ROLE_KEY"
   ```

</template>
<template #Olares-CLI>

Run these commands on the Olares host or [install Olares CLI and sign in](../developer/cli-install.md) on your computer.

In each command, replace `laresprime` with the Olares username used to install Supabase.

1. List the Supabase Pods:

   ```bash
   olares-cli cluster pod list -n supabase-laresprime
   ```

   Example output (first three columns):

   ```text
   NAME                        READY  STATUS
   supavisor-5c44c65ccd-ktjw7  3/3    Running
   supabase-6765755c6-q2q5k    4/4    Running
   db-6dc68d5dcd-m78rt         3/3    Running
   backend-b6544fb9c-rj79m     9/9    Running
   ```

   In the `NAME` column, copy the full name that starts with `supabase-` and shows `Running`. In this example, it's `supabase-6765755c6-q2q5k`.

2. List the containers in that Pod. In this command and the next, replace the name after `/` with the one you copied.

   ```bash
   olares-cli cluster container list supabase-laresprime/supabase-6765755c6-q2q5k
   ```

   Example output (selected columns):

   ```text
   CONTAINER             STATE
   linkerd-proxy         Running
   studio                Running
   gateway               Running
   olares-mesh-in-agent  Running
   ```

   Check that the `studio` container is running. If `studio` isn't listed, repeat this step with another running Pod whose name starts with `supabase-`.

3. Keep the same Pod name and use `-c studio` to display the key from the `studio` container:

   ```bash
   olares-cli cluster pod exec supabase-laresprime/supabase-6765755c6-q2q5k -c studio -- sh -ec '. /runtime/keys.env && printf "%s\n" "$SERVICE_ROLE_KEY"'
   ```

   Example output (key shortened):

   ```text
   eyJhbGciOi...example...X7q9
   ```

   Copy the entire key from your terminal, even if it wraps onto multiple lines. Exclude the command and the shell prompt.

</template>
</tabs>

## Install and sign in to Rerun

:::info First workspace
Rerun includes one browser engine for the first workspace. Use the same email address each time you sign in. A different email address can open a separate workspace without the included engine.
:::

1. Open Market, find Rerun, and start the installation.
2. Paste the key from the command output into **SUPABASE_SECRET_KEY** and complete the installation.
3. Open Rerun, enter your email address, and click **Continue with email**.
4. Enter the six-digit code from your inbox to open **My workspace**.

## Check the chat connection

1. In **My workspace**, click the purple robot in the lower-right corner to open the Chief of Staff chat.
2. On the **Ask** tab, keep **Default · Rerun** selected and send a short test message.

If you don't get a reply, check that **Default models** > **Chat** in [Olares Router](olares-router.md#choose-a-default-system-name) shows `Callable`.

## FAQs

### Why haven't I received a sign-in code?

Check your spam folder. In [your SMTP settings](../manual/configure-smtp.md#entering-system-smtp-variables), make sure `OLARES_USER_SMTP_ENABLED` is `true` and click **Apply** after any changes. Then request a new code.

### What if Router lists no chat models?

Install a compatible chat model from Market, such as Qwen3.8-27B (llama.cpp). Return to **Default models** > **Chat** in Router and select it. Wait for `Callable` before sending your message.

### Why can't I see the Chief of Staff chat?

Look for the purple robot in the lower-right corner of the board. If it's missing, check that you're in the first workspace. Open **My workspace** > **Servers** to check whether the workspace has a server. If you see only **Add a server**, ask the person who set up Rerun which workspace to use.

## Back up Rerun

Ask an administrator to back up the following items together and restrict access to the backups:

- Rerun's dedicated database in Supabase.
- Both persistent volumes for workspace files and browser data (8 GiB each).
- The `rerun-installer` Kubernetes Secret containing the Supabase service role key.

## Learn more

- [Rerun documentation](https://docs.rerun.build/): Learn how to create AI coworkers and schedule tasks.
