---
outline: [2, 3]
description: Back up both OpenClaw apps, migrate chats, attachments, workspace files, memories, and custom skills with Lares or Olares CLI, and check your data in the new app.
head:
  - - meta
    - name: keywords
      content: Olares, OpenClaw, OpenClaw (Legacy), Lares, Olares CLI, data migration, chat history, backup, rollback
app_version: "3.0.5"
doc_version: "1.0"
doc_updated: "2026-12-31"
---

# Migrate data from OpenClaw (Legacy)

OpenClaw changed how it handles settings, isolates tools, and manages plugins. To support these changes, Olares released the new OpenClaw as a separate app. You can install it alongside [OpenClaw (Legacy)](openclaw-legacy/openclaw.md), but you can't upgrade the legacy app in place.

The two apps store their data separately. Migrate your data to continue using your chats, attachments, workspace files, memories, and compatible custom skills in the new app. If you prefer to start fresh, [install OpenClaw](openclaw.md#install-openclaw) and skip the migration.

## Learning objectives

- Back up both apps and migrate your data with Lares or Olares CLI.
- Check your data and settings in the new app.
- Switch back to the legacy app or restore the new app's previous data.

## Prerequisites

- Olares 1.12.8 or later.
- The legacy app contains the data you want to migrate and has a chat history. In Market, check **Chart version** on the app's details page. **OpenClaw (Legacy)** uses chart 2.x.x. Earlier releases (chart 1.x.x) might still appear as **OpenClaw**.
- You've [installed the new OpenClaw](openclaw.md#install-openclaw) (chart 3.x.x) and opened it at least once. Before migrating, update the new OpenClaw app to the latest version.
- Both apps are installed on the same Olares device. Clones aren't supported.
- Your Olares account can manage both apps and access their files and settings.
- The ZIP archive of the legacy app's `Data/clawdbot/config/` folder must be no larger than 5 GiB. The new app skips dependency caches during import, but they still count toward the ZIP size if included. The new app can import up to 100,000 files totaling no more than 5 GiB after extraction. Leave extra space for extraction and the rollback copy.

## Prepare for migration

Complete these checks in both apps before backing up their data.

1. **Record environment variables**: If you changed environment variables in either app, go to **Applications** in Olares Settings, select the app, and open **Manage environment variables**. Record each app's custom values separately. You can take screenshots of non-sensitive values, and store secrets in a password manager.
2. **Review messaging channels and scheduled tasks**: Once the new app starts after migration, OpenClaw can reply to messages on Discord and other connected channels and run scheduled tasks at their usual times. To review the migrated settings before these features resume, disable the messaging channels or pause the scheduled tasks in the legacy app. You can turn them back on in the new app after checking the settings.
3. **Wait for running tasks**: Let any running tasks in both apps finish.

## Back up both apps

Back up both apps in Files so you can recover your data if needed. Each app stores its data in a folder named after its app ID.

- **OpenClaw (Legacy)**: `Data/clawdbot/`
- **OpenClaw**: `Data/openclaw/`

The backups can contain credentials, so store them in a private folder outside both apps. Make sure you have enough free space for both backups and a temporary copy of the legacy data.

1. Open Market, go to **My Olares**, select **Stop** from each app's operation menu, and wait for both apps to show **Stopped**.
2. Open Files, go to **Home**, and create a private backup folder such as `OpenClaw-backup`.
3. Go to **Application** > **Data**, right-click the legacy app's `clawdbot` folder, and select **Copy**.
4. Return to **Home**, open the backup folder, and select **Paste**.
5. Repeat steps 3 and 4 to copy the new app's `openclaw` folder into the same backup folder.
6. Verify both backups.
   - **Legacy app**: Check that `clawdbot/config/agents/main/agent/openclaw-agent.sqlite`, which stores your chat history, is larger than zero bytes.
   - **New app**: Open `openclaw/migration/README.md` to check that you can read files in the backup.

   If any files were skipped or access was denied, ask your administrator for help before continuing.

## Migrate your data

:::warning Migration replaces data and settings in the new app
Migration replaces the new app's existing data and settings with those from the legacy app. The two apps' data won't be merged. The legacy app keeps its original data.
:::

Once you've checked both backups, you can migrate your data from the legacy app to the new app in a [Lares](#option-1-use-lares) chat or from your terminal with [Olares CLI](#option-2-use-olares-cli). Use only one migration method at a time.

Both methods show a preview first with the source and destination apps. Review the preview, then confirm to start transferring data or cancel without changing anything.

### Option 1. Use Lares

1. Open Lares from Launchpad, start a new chat, and select **Glimmer 1.5 NVFP4 (Basalt)** or another [model that supports tool calls](lares.md#prepare-the-model).
2. Copy and send the following prompt. Keep both app IDs as written. If Lares can't find the guide, give it the path `drive/Data/openclaw/migration/README.md`.

   ```text
   Preview the data migration from clawdbot to openclaw using the guide in Olares Files.
   ```

3. If Lares asks you to identify the apps, select `clawdbot` as the source and `openclaw` as the destination. This only sets the direction.
4. Wait for Lares to verify the migration script against the new app's Market listing. Stop if verification fails or Lares proposes copying the data manually.
5. On the confirmation card, check that the source is `clawdbot` and the destination is `openclaw`. Review the warning about replacing the new app's data and settings. Credentials, messaging channels, and scheduled tasks can also transfer.
6. To proceed, select **Confirm migration** and click **Submit** within 10 minutes of the preview. If the card is missing or has expired, ask Lares to check the migration status before requesting a new preview. You can't confirm the migration with a text reply.

   If the direction is wrong or unclear, or you only want a preview, select **Cancel** and click **Submit**. Once Lares confirms cancellation, you can restart the legacy app in Market and leave the new app stopped.

7. Wait for Lares to report that the migration is complete (`IMPORTED`), then [check your data](#check-your-data-in-openclaw).

### Option 2. Use Olares CLI

1. Before you begin, make sure both tools are ready to use on your computer.
   - Python 3 is installed. On Windows, if you use `python` to start Python 3, replace `python3` with `python` in the commands below.
   - You've [installed Olares CLI and signed in](../developer/cli-install.md) with the account that manages both apps.
2. Download and extract the [migration tool](/skills/olares-agent-migration.zip). Open a terminal in the extracted `olares-agent-migration/scripts` folder.
3. Check the migration status.

   ```bash
   python3 migrate.py openclaw status
   ```

   For a first migration, look for `Status: FRESH pending: False`. If you see `pending: True`, wait for the previous command to finish. If the command was interrupted or timed out, [check the migration status](#recover-from-an-interrupted-migration) before proceeding.

4. Run the following command to preview the migration. The tool waits for your confirmation.

   ```bash
   python3 migrate.py openclaw migrate
   ```

5. Look for `MARKET VERIFIED` in the terminal to confirm that the migration script passed verification. If verification fails, stop. In the preview, check that the app ID on the **Source** line is `clawdbot` and the app ID on the **Target** line is `openclaw`. In the following example, `<version>` stands for each app's chart version.

   ```text
   Source: OpenClaw (Legacy) clawdbot <version> stopped
   Target: OpenClaw openclaw <version> stopped
   No independent backup is created. Back up both apps yourself. Both stop. The old app stays stopped.
   Replace target, keep rollback copy. Credentials may transfer.
   Type MIGRATE openclaw to proceed, Enter to cancel >
   ```

6. At the prompt, type `MIGRATE openclaw` within 10 minutes and press **Enter** to start the migration. To cancel, press **Enter** without typing anything.
7. Wait for the migration to finish. When the migration succeeds, the terminal displays `IMPORTED` along with the number of sessions and transcript events transferred, as in this example.

   ```text
   IMPORTED {'session_nodes': 3, 'transcript_events': 39}
   ```

8. Run the following command again to verify the migration status.

   ```bash
   python3 migrate.py openclaw status
   ```

   Check that the output shows `Status: IMPORTED pending: False`.

## Check your data in OpenClaw

After migration, the new app starts and the legacy app stays stopped to avoid duplicate replies and scheduled tasks. Keep both backups while you check the migration report and try your usual tasks in the new app.

1. In Market, open **My Olares** and check that the new app is running and the legacy app is stopped.
2. In Files, open `Data/openclaw/migration/result.json`. Check the session count (`session_nodes`) and event count (`transcript_events`) under `history`. Look under `review` for conflicts, missing permissions, or settings that need attention.
3. In the new OpenClaw app, open a familiar chat from the legacy app and send a test message without sensitive information. Check the features you normally use, such as file access, memory, and custom skills.

:::details Check attachments in old chats
If you've already migrated your data, you don't need to migrate again after updating OpenClaw to the latest version.

Open a chat where OpenClaw previously read an attachment and ask it to analyze the file again. If OpenClaw can't read the file, follow these steps.

1. In Files, open `Data/openclaw/agent/live/workspace/` and find the file in a folder whose name starts with `imported-attachments`.
2. In the same chat, send the file path relative to the workspace, such as `imported-attachments/report.pdf`. Use the exact folder name shown in Files, including any suffix.
:::

:::details Check models, messaging channels, and tools
- Check that the expected model responds. Compatible provider settings, API keys, and active sessions managed by OpenClaw can transfer. Sign in again if your session expired or you signed in only through an external CLI.
- If you use messaging channels, check that your bots are connected and only authorized users can access them. Pair WhatsApp again. For supported Slack and Feishu configurations, the migration tool can download missing plugins. Check your internet connection and make sure each channel you want to use is enabled.
- If you paused scheduled tasks, check their schedules, permissions, and delivery settings before enabling them in the new app.
- Reinstall any Homebrew, pip, or npm packages your tools need. Docker environments stay in the legacy app.
:::

Once your data looks right, continue with the [OpenClaw guide](openclaw.md) to personalize your assistant.

## Recover from an interrupted migration

If the migration doesn't finish, check the migration status to determine what to do next.

Ask Lares to check the migration status or run `python3 migrate.py openclaw status` in the migration tool's `scripts` folder.

- **The migration stopped during the initial checks.** No data was transferred. If you use Olares CLI, you may see `Stopped during preflight` in the terminal. Check your account permissions, app versions and sources, the script's SHA-256 checksum, and the legacy chat database.
- **The migration was interrupted or timed out.** The new app may still be importing data. Keep both apps and all migration files. Check your network connection, available storage, and both apps' status in Market. Don't start another migration while the first one is running.
  - If you see `IMPORTED` with `pending: False`, [check your data in the new app](#check-your-data-in-openclaw).
  - If you see `IMPORTED` with `pending: True`, wait for the previous command to finish and the new app to finish starting. Check the status again. If it still shows `IMPORTED` with `pending: True`, run the same migration command again to verify the receipt and finish cleanup. This won't import the data again.
- **The new app rejected the import (`REJECTED`).** Open `Data/openclaw/migration/result.json` in Files. If you see `previousFailure: native`, check `failedReason` first. If validation fails, the new app tries to restore its pre-migration data. A successful restore doesn't mean the migration succeeded.

  If the new app rejected the import before switching to the imported data, fix the reported problem, then upgrade the new app or restart it once. Check the status again. The app won't retry automatically. Only when you see `FRESH` with `pending: False` should you back up both apps again, then start and confirm a new migration with Lares or Olares CLI.
- **The import is rejected again or you see `Receipt mismatch`.** Stop retrying and keep all migration files. A receipt mismatch means the migration script couldn't verify that the result belongs to this migration. Contact support and share only the failed step and status. Keep archives, keys, and full logs private.

## Switch back or roll back

Switching back to the legacy app keeps the data in both apps unchanged. Rolling back the migration restores the data and settings the new app had before migration, and you can't migrate again afterwards.

### Switch back to the legacy app

If you prefer the legacy app and still have it installed with its original data, you can switch back in Market without undoing the migration.

When you reopen the legacy app, you'll see the data it had before migration. Any changes you make in one app after migration stay in that app and don't sync to the other.

1. Open Market, go to **My Olares**, and stop the new **OpenClaw** app.
2. Once the new app shows **Stopped**, start the legacy app.

### Roll back the migration

If you want to keep using the new app and recover the data replaced during migration, use Lares or Olares CLI to roll back the migration.

- **Rollback restores** the chats, memories, skills, and assistant settings you had in the new app before migration.
- **Rollback doesn't restore** sandbox packages, your Olares CLI sign-in status, or app settings in Olares Settings to their pre-migration state.

:::warning You can't migrate again after rollback
When you roll back, OpenClaw archives the imported data and any changes you made after migration. To protect this archive, the migration tool blocks further imports. Contact support if you need to migrate again.
:::

1. Back up the new app's `Data/openclaw/` folder in Files and keep the legacy app stopped.
2. Choose one way to preview the rollback.

   - In a new Lares chat, send the following prompt.

     ```text
     Restore OpenClaw (openclaw) to its state before the transfer. Preview the rollback using the destination's Market instructions and show a native single-choice confirmation card. Wait for my selection.
     ```

   - For Olares CLI, run the following command in the [migration tool's `scripts` folder](#option-2-use-olares-cli).

     ```bash
     python3 migrate.py openclaw rollback
     ```

     The terminal shows the current migration status and a rollback preview. In this example, `IMPORTED` means the previous migration completed. The rollback hasn't started yet.

     ```text
     Status: IMPORTED pending: False
     ...
     Source: OpenClaw (Legacy) clawdbot <version> stopped
     Target: OpenClaw openclaw <version> running
     ...
     Restore pre-import target and archive all post-import changes.
     Type ROLLBACK openclaw to proceed, Enter to cancel >
     ```

3. Check that the rollback will restore **OpenClaw** (`openclaw`) to its pre-migration state. Confirm or cancel within 10 minutes.
   - In Lares, select **Confirm rollback** or **Cancel**, then click **Submit**.
   - In the terminal, type `ROLLBACK openclaw` and press **Enter** to confirm. Press **Enter** alone to cancel.
4. Wait for the rollback to finish. If you're using Olares CLI, the terminal displays a message like this when the rollback succeeds.

   ```text
   ROLLED_BACK {}
   Pre-import target restored. Changes since import are archived in agent/rolled-back.
   ```

5. In Market, check that the new app is running and the legacy app is stopped. Open the new app and verify that your previous data and settings have been restored.

   Keep the archived data and settings in `Data/openclaw/agent/rolled-back/`.
