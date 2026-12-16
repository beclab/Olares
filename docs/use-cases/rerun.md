---
outline: [2, 3]
description: Set up Supabase, SMTP, and a default chat model on Olares. Install Rerun, sign in with an email code, send messages, and upload files.
head:
  - - meta
    - name: keywords
      content: "Olares, Rerun, Supabase, SMTP, email verification code, AI workspace"
app_version: "0.1.24"
doc_version: "1.15"
doc_updated: "2026-12-16"
---

# Install and use Rerun on Olares

Rerun gives your AI coworkers a workspace with a built-in browser and persistent file storage. You can assign tasks in chat, upload files, and pick up where you left off after restarting the app.

In this tutorial, you'll install Rerun on Olares, sign in with an email verification code, and ask an AI coworker to turn meeting notes into action items.

## Learning objectives

- Set up Supabase, SMTP, and a default chat model, then install Rerun.
- Sign in with an email verification code and turn meeting notes from a message or an uploaded file into a to-do list with an AI coworker.
- Access your previous conversations and files after restarting Rerun.

## Before you start

Use an `amd64` device running Olares 1.12.7 or later. Use the same Olares account to complete the setup and install Rerun.

### Set up Supabase

Rerun uses Supabase to store workspace data. If other apps under the same Olares account already use a local instance of Supabase 0.0.15 or later, you can reuse it.

If you haven't installed Supabase yet, install it from Olares Market. If you're running a version earlier than 0.0.15, update it first. Make sure Supabase is running before you continue.

### Configure email delivery

Rerun uses your Olares account's SMTP service to send sign-in codes. Open **Settings** > **Advanced** > **System environment variables**. Use the environment variable list in the [SMTP setup instructions](https://www.olares.com/docs/use-cases/karakeep#configure-smtp-for-email-invitations) to set the SMTP server address and sender email address. Configure the port, encryption protocol, username, and credentials as required by your email provider.

### Set the default chat model

Rerun uses the `default-chat` route in Olares Router to access a chat model. You don't need a separate OpenRouter API key.

1. Open Olares Router (version 1.0.0 or later) and select **Default models**.
2. Select a model for **Chat** and check that its status is **Callable**.

If no models are listed under **Chat**, first check that you have a chat model available. For help setting the default model, see the [**Olares Router guide**](https://www.olares.com/docs/use-cases/olares-router).

## Get the Supabase service role key

When you install Rerun, enter the value of the Supabase `SERVICE_ROLE_KEY` in the `SUPABASE_SECRET_KEY` field. Use either method below to get the key. The examples use `laresprime` as the Olares username and `supabase-laresprime` as the namespace.

:::warning
The service role key grants elevated privileges. Never paste it into a chat or share terminal screenshots that show it.
:::

### Use Control Hub

1. Open Control Hub, click **Browse**, and select the namespace for the account that installed Supabase, such as `supabase-laresprime`.
2. Under **Deployments**, expand `supabase` and select a running Pod whose name starts with `supabase-`.
3. In the **Containers** list, click the terminal icon next to `studio`.
4. Run the following command in the terminal and copy the key it prints.

   ```sh
   . /runtime/keys.env && printf '%s\n' "$SERVICE_ROLE_KEY"
   ```

### Use Olares CLI

The Olares host comes with the CLI installed at `/usr/local/bin/olares-cli`. If you're using another computer, [install Olares CLI and sign in](https://www.olares.com/docs/developer/cli-install) first.

1. Replace `laresprime` with the Olares username of the account that installed Supabase, then run the command to list the Pods in that namespace.

   ```sh
   olares-cli cluster pod list -n supabase-laresprime
   ```

2. Find a running Pod whose name starts with `supabase-` and copy its full name.
3. Replace `laresprime` with the same username and `POD_NAME` with the Pod name you copied. Run the command to list the containers in the Pod.

   ```sh
   olares-cli cluster container list supabase-laresprime/POD_NAME
   ```

4. Look for `studio` in the container list. If it's missing, check the other running Pods whose names start with `supabase-`.
5. Replace `laresprime` and `POD_NAME` below with your username and the name of the Pod that contains `studio`. Run the command and copy the key it prints.

   ```sh
   olares-cli cluster pod exec supabase-laresprime/POD_NAME -c studio -- sh -ec '. /runtime/keys.env && printf "%s\n" "$SERVICE_ROLE_KEY"'
   ```

## Install and sign in to Rerun

1. Search for Rerun in Olares Market, open its details page, and click **Install**.
2. Paste the key you copied into the `SUPABASE_SECRET_KEY` field and complete the installation.
3. Wait until the app status changes to **Running**, then open Rerun.
4. Enter your email address and click **Continue with email**. Leave the sign-in page open.
5. Check your inbox for a six-digit code from Rerun. Return to the sign-in page and enter the code.

If the code doesn't arrive, check your spam folder first, then review the SMTP settings for your Olares account.

## Use Rerun

After you sign in, Rerun opens **My workspace** automatically. Use the **Ask** panel on the right to chat with your AI coworker.

### Send your first message

Keep **Default · Rerun** selected. Describe the task in the message box and send it. For example, ask your AI coworker to organize these meeting notes.

```text
Turn these meeting notes into a to-do list. Include the owner and deadline for each task.

Lin will summarize user feedback by Wednesday. Chen will update the product overview by Friday. We haven't set a time for the next meeting yet.
```

The reply should list each task, who owns it, and when it is due. You can follow up in the same chat by asking “What still needs to be confirmed?”

If you don't get a reply, open **Default models** in Olares Router and check that the status of **Chat** is **Callable**.

### Upload an attachment

If your meeting notes are saved in a file, you can upload it directly.

1. In the **Ask** panel on the right, attach the text file containing your meeting notes.
2. Type “Turn the attached meeting notes into a to-do list. Include the owner and deadline for each task.” Then send the message.
3. Review the attachment and the to-do list your AI coworker created in the chat.

## Check your workspace after restarting Rerun

Wait for the current task to finish, then pause Rerun in Olares Market and start it again. Once Rerun is running, open it from Launchpad.

- If you're still signed in, you can return directly to your workspace.
- If the sign-in page appears, sign in with the same email address you used before.

Your chat history and files are still available.

## Storage and backups

Rerun uses a dedicated database in Supabase. It stores workspace files and browser engine data on separate persistent volumes, each with 8 GiB of storage.

Rerun stores the Supabase service role key you provided during installation in a Kubernetes Secret named `rerun-installer`. Each time Kubernetes recreates the web Pod, only the database init container reads the key. Rerun uses its own credentials during normal operation.

Back up the following items together and restrict access to the backups.

- The dedicated Rerun database in Supabase
- Both persistent volumes containing workspace files and browser engine data
- The `rerun-installer` Kubernetes Secret containing the installation key

## Learn more

- [**Set system environment variables**](https://www.olares.com/docs/manual/manage-system-env): Review and update the SMTP settings Rerun uses to send sign-in codes.
- [**Manage workloads in Control Hub**](https://www.olares.com/docs/manual/olares/controlhub/manage-workload): Learn how to find an app’s namespace, workloads, and Pods.
- [**Rerun documentation**](https://docs.rerun.build/): Learn how to create AI coworkers, run tasks in the browser, and schedule tasks.
