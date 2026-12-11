---
outline: [2, 3]
description: Set up Rerun on Olares, sign in with an email code, and open your first workspace with its browser engine.
head:
  - - meta
    - name: keywords
      content: "Olares, Rerun, Supabase, email sign-in, browser engine"
app_version: "0.1.19"
doc_version: "1.8"
doc_updated: "2026-12-11"
---

# Open your first Rerun workspace on Olares

Rerun pairs an AI coworker with a browser and persistent files. You can install it on the same local Supabase instance that your other Olares apps already use.

## Learning objectives

- Install Rerun with its local database and email sign-in service.
- Sign in and open the workspace attached to your browser engine.

## Prepare email sign-in

Use an **amd64** Olares device and configure outgoing email (SMTP) for the current Olares user. Rerun uses this sender and its security setting to deliver sign-in codes. Supabase keeps its own email templates.

Use the existing local **Supabase** Market app (0.0.15 or later) under the same user. Rerun connects through the session pool port that Supabase publishes on your Olares device. The installer creates a separate database inside that instance. Rerun has its own accounts and file buckets. You can use the same email address in another app and sign in to each independently.

## Get the two Supabase keys

Use an administrator account for the Olares instance that hosts Supabase. Copy the existing values once. Reading them does not rotate the keys used by other apps.

| Rerun installation field | Value from Supabase |
| --- | --- |
| `SUPABASE_PUBLISHABLE_KEY` | `ANON_KEY` (anon) |
| `SUPABASE_SECRET_KEY` | `SERVICE_ROLE_KEY` (service_role) |

**With Lares.** Ask: “Find the running Studio pod for my local Supabase Market app. Give me the two read-only commands for my terminal to retrieve ANON_KEY and SERVICE_ROLE_KEY from /runtime/keys.env in the studio container. Keep the key values out of this chat.” Run the commands locally and paste each result into its matching Market field.

**With the Olares CLI.** In your administrator terminal, replace `USER` with the Olares username that owns Supabase. Run the first command and replace `POD` in the next two commands with the running pod named `supabase-…` that contains the `studio` container.

```sh
olares-cli cluster pod list -n supabase-USER
olares-cli cluster pod exec supabase-USER/POD -c studio -- sh -ec '. /runtime/keys.env && printenv ANON_KEY'
olares-cli cluster pod exec supabase-USER/POD -c studio -- sh -ec '. /runtime/keys.env && printenv SERVICE_ROLE_KEY'
```

The service role key can bypass row-level security. Keep its value in your private terminal and the Rerun installation form.

## Install and sign in

1. As an administrator, open **Rerun** in **Market** and click **Install**. Enter the project's **anon** key in `SUPABASE_PUBLISHABLE_KEY` and its **service_role** key in `SUPABASE_SECRET_KEY` (server only). Both project keys stay on the server. Enter them once. The installer discovers Supabase and runs the database migrations automatically. Wait until it is running.
2. Open **Rerun** from the Olares desktop. Enter your email address and select **Continue with email**.
3. Open the sign-in email and enter its six-digit code on the same page. If the email has not arrived, check your spam folder and the outgoing email settings of your Olares user.

## Open your workspace

Follow the welcome screens. The first workspace includes one browser engine. When the engine is ready, enter the workspace. On a fresh installation, the workspace is named **My workspace**. You can close the tab and return through the Olares desktop to continue in the same workspace.

Keep **Default · Rerun** selected and send a short message such as “What is 2 + 2?” The coworker uses the model configured as `default-chat` in Olares Router. Router needs a callable chat model. You do not need an OpenRouter API key in Rerun.

Supabase stores the app’s database and file buckets. The browser engine keeps its own files on its persistent volume. Use the Market upgrade action to retain your workspace. For a backup, include the database, Supabase Storage, engine data and Rerun installation secrets.
