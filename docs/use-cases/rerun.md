---
outline: [2, 3]
description: Set up Rerun on Olares, sign in with an email code, and open your first workspace with its browser engine.
head:
  - - meta
    - name: keywords
      content: "Olares, Rerun, Supabase, email sign-in, browser engine"
app_version: "0.1.19"
doc_version: "1.7"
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

## Install and sign in

1. As an administrator, open **Rerun** in **Market** and click **Install**. Enter the project's **anon** key in `SUPABASE_PUBLISHABLE_KEY` and its **service_role** key in `SUPABASE_SECRET_KEY` (server only). Both project keys stay on the server. Enter them once. The installer discovers Supabase and runs the database migrations automatically. Wait until it is running.
2. Open **Rerun** from the Olares desktop. Enter your email address and select **Continue with email**.
3. Open the sign-in email and enter its six-digit code on the same page. If the email has not arrived, check your spam folder and the outgoing email settings of your Olares user.

## Open your workspace

Follow the welcome screens. The first workspace includes one browser engine. When the engine is ready, enter the workspace. On a fresh installation, the workspace is named **My workspace**. You can close the tab and return through the Olares desktop to continue in the same workspace.

Keep **Default · Rerun** selected and send a short message such as “What is 2 + 2?” The coworker uses the model configured as `default-chat` in Olares Router. Router needs a callable chat model. You do not need an OpenRouter API key in Rerun.

Supabase stores the app’s database and file buckets. The browser engine keeps its own files on its persistent volume. Use the Market upgrade action to retain your workspace. For a backup, include the database, Supabase Storage, engine data and Rerun installation secrets.
