---
outline: [2, 3]
description: Migrate chats, files, memories, and custom skills from Hermes Agent (Legacy) with Lares or Olares CLI. Back up both apps and check your data in the new app.
head:
  - - meta
    - name: keywords
      content: Olares, Hermes Agent, Hermes Agent (Legacy), Lares, Olares CLI, data migration, chat history, backup, rollback
app_version: "3.0.1"
doc_version: "1.0"
doc_updated: "2026-12-31"
---

# Migrate data from Hermes Agent (Legacy)

Hermes Agent 1.0 introduced significant breaking changes to its design. To accommodate these changes, Olares redesigned how Hermes Agent is deployed.

The new deployment does not support in-place upgrades from [Hermes Agent (Legacy)](hermes-legacy.md). Olares therefore released the new **Hermes Agent** as a separate app. Both apps store their data independently, so you can try the new app without affecting the legacy app.

To continue using your existing data, you can migrate your chat history, attachments, workspace files, memories, and custom skills to the new app. If you prefer to start fresh, simply [install Hermes Agent](hermes.md#install-hermes-agent) and skip the migration.

## Prerequisites

- **Hermes Agent (Legacy)** (chart 2.x.x) contains the data you want to migrate. Earlier versions of the legacy app (chart 1.x.x) may still appear as **Hermes Agent** in Market.
- You've [installed the new **Hermes Agent**](hermes.md#install-hermes-agent) (chart 3.x.x) and opened it at least once. Before migrating, update the new Hermes Agent app to the latest version.
- Both apps are installed on the same Olares device. Clones aren't supported.
- Your Olares account can manage both apps and access their files and settings.
- The ZIP archive of the legacy app's `Data/hermesagent/home/` folder must be no larger than 5 GiB. The new app skips dependency caches during import, but they still count toward the ZIP size if included. The new app can import up to 100,000 files totaling no more than 5 GiB after extraction. Leave extra space for extraction and the rollback copy.

## Prepare for migration

Complete these checks in both apps before backing up their data.

1. **Record environment variables**: If you changed environment variables in either app, go to **Applications** in Olares Settings, select the app, and open **Manage environment variables**. Record each app's custom values separately. You can take screenshots of non-sensitive values, and store secrets in a password manager.
2. **Review messaging channels and scheduled tasks**: Once the new app starts after migration, Hermes can reply to messages on Discord and other connected channels and run scheduled tasks at their usual times. To review the migrated settings before these features resume, disable the messaging channels or pause the scheduled tasks in the legacy app. You can turn them back on in the new app after checking the settings.
3. **Wait for running tasks**: Let any running tasks in both apps finish.

## Back up both apps

Back up both apps in Files so you can recover your data if needed. Each app stores its data in a folder named after its app ID.

- **Hermes Agent (Legacy)**: `Data/hermesagent/`
- **Hermes Agent**: `Data/hermesagent2/`

The backups can contain credentials, so store them in a private folder outside both apps. Make sure you have enough free space for both backups and a temporary copy of the legacy data.

1. Open Market, go to **My Olares**, select **Stop** from each app's operation menu, and wait for both apps to show **Stopped**.
2. Open Files, go to **Home**, and create a private backup folder such as `Hermes-backup`.
3. Go to **Application** > **Data**, right-click the legacy app's `hermesagent` folder, and select **Copy**.
4. Return to **Home**, open the backup folder, and select **Paste**.
5. Repeat steps 3 and 4 to copy the new app's `hermesagent2` folder into the same backup folder.
6. Verify both backups.
   - **Legacy app**: Check that `hermesagent/home/state.db`, which stores your chat history, is larger than zero bytes.
   - **New app**: Open `hermesagent2/migration/README.md` to check that you can read files in the backup.

   If any files were skipped or access was denied, ask your administrator for help before continuing.

## Migrate your data

:::warning Migration replaces data and settings in the new app
Migration replaces the new app's existing data and settings with those from the legacy app. The two apps' data won't be merged. The legacy app keeps its original data.
:::

Once you've checked both backups, you can migrate your data from the legacy app to the new app in a [Lares](#option-1-use-lares) chat or from your terminal with [Olares CLI](#option-2-use-olares-cli). Use only one migration method at a time.

Both methods show a preview first with the source and destination apps. Review the preview, then confirm to start transferring data or cancel without changing anything.

### Option 1. Use Lares

1. Open Lares from Launchpad, start a new chat, and select **Glimmer 1.5 NVFP4 (Basalt)** or another [model that supports tool calls](lares.md#prepare-the-model).
2. Copy and send the following prompt. Keep both app IDs as written. If Lares can't find the guide, give it the path `drive/Data/hermesagent2/migration/README.md`.

   ```text
   Preview the data migration from hermesagent to hermesagent2 using the guide in Olares Files.
   ```

3. If Lares asks you to identify the apps, select `hermesagent` as the source and `hermesagent2` as the destination. This only sets the direction.
4. Wait for Lares to verify the migration script against the new app's Market listing. Stop if verification fails or Lares proposes copying the data manually.
5. On the confirmation card, check that the source is `hermesagent` and the destination is `hermesagent2`. Review the warning about replacing the new app's data and settings. Credentials, messaging channels, and scheduled tasks can also transfer.
6. To proceed, select **Confirm migration** and click **Submit** within 10 minutes of the preview. If the card is missing or has expired, ask Lares to check the migration status before requesting a new preview. You can't confirm the migration with a text reply.

   If the direction is wrong or unclear, or you only want a preview, select **Cancel** and click **Submit**. Once Lares confirms cancellation, you can restart the legacy app in Market and leave the new app stopped.

7. Wait for Lares to report that the migration is complete (`IMPORTED`), then [check your data](#check-your-data-in-hermes-agent).

### Option 2. Use Olares CLI

<!-- Maintainers: The ZIP and public/skills/olares-agent-migration/ use beclab/Olares #4708 (4327cd03f9310278d5d119b5ce0266866ecc2046) with scripts/hermes_transfer.py copied from hermesagent2/migration/migrate.py in Above-Os/terminus-apps #5231 (ce3d7f5b9953831cc22d35dd5ab0057edfff2841). Before release, verify both copies against the published chart's MIGRATION_SHA256 and keep both language versions in sync. -->

1. Before you begin, make sure both tools are ready to use on your computer.
   - Python 3 is installed. On Windows, if you use `python` to start Python 3, replace `python3` with `python` in the commands below.
   - You've [installed Olares CLI and signed in](../developer/cli-install.md) with the account that manages both apps.
2. Download and extract the [migration tool](/skills/olares-agent-migration.zip). Open a terminal in the extracted `olares-agent-migration/scripts` folder.
3. Check the migration status.

   ```bash
   python3 migrate.py hermes status
   ```

   For a first migration, look for `Status: FRESH pending: False`. If you see `pending: True`, wait for the previous command to finish. If the command was interrupted or timed out, [check the migration status](#recover-from-an-interrupted-migration) before proceeding.

4. Run the following command to preview the migration. The tool waits for your confirmation.

   ```bash
   python3 migrate.py hermes migrate
   ```

5. Look for `MARKET VERIFIED` in the terminal to confirm that the migration script passed verification. If verification fails, stop. In the preview, check that the app ID on the **Source** line is `hermesagent` and the app ID on the **Target** line is `hermesagent2`. In the following example, `<version>` stands for each app's chart version.

   ```text
   Source: Hermes Agent (Legacy) hermesagent <version> stopped
   Target: Hermes Agent hermesagent2 <version> running
   No independent backup is created. Back up both apps yourself. Both stop. The old app stays stopped.
   Replace target, keep rollback copy. Credentials may transfer.
   Type MIGRATE hermesagent2 to proceed, Enter to cancel >
   ```

6. At the prompt, type `MIGRATE hermesagent2` within 10 minutes and press **Enter** to start the migration. To cancel, press **Enter** without typing anything.
7. Wait for the migration to finish. When the migration succeeds, the terminal displays `IMPORTED` along with the number of messages and chat sessions transferred. For example:

   ```text
   IMPORTED {'messages': 92, 'sessions': 8}
   ```

8. Run the following command again to verify the migration status.

   ```bash
   python3 migrate.py hermes status
   ```

   Check that the output shows `Status: IMPORTED pending: False`.

## Check your data in Hermes Agent

After migration, the new app starts and the legacy app stays stopped to avoid duplicate replies and scheduled tasks. Keep both backups while you check the migration report and try your usual tasks in the new app.

1. In Market, open **My Olares** and check that the new app is running and the legacy app is stopped.
2. In Files, open `Data/hermesagent2/migration/result.json`. Check the session and message counts under `history`. Look under `review` for conflicts, missing permissions, or settings that need attention.
3. Open the new Hermes Agent app and check the features you normally use, such as chat, file access, memory, and custom skills.

:::details Check channel permissions and API keys
- If you use messaging channels, check that your bots are connected and only authorized users can access them.
- If you use OpenAI or Anthropic, check that Hermes is using the expected API key. Keys configured through Olares integrations take precedence over those in the legacy app's `.env` file.
- If you connected apps such as Open WebUI through the legacy app's Gateway API, [set up the Gateway API in the new app](hermes.md#connect-hermes-agent-to-other-applications). Update each connection with the new endpoint and the key you generated for `GATEWAY_CHAT_KEY`.
:::

Once your data looks right, continue with the [Hermes Agent guide](hermes.md) to configure messaging channels or connect other apps.

## Recover from an interrupted migration

If the migration doesn't finish, check the migration status to determine what to do next.

Ask Lares to check the migration status or run `python3 migrate.py hermes status` in the migration tool's `scripts` folder.

- **The migration stopped during the initial checks.** No data was transferred. If you use Olares CLI, you may see `Stopped during preflight` in the terminal. Check your account permissions, app versions and sources, the script's SHA-256 checksum, and the legacy chat database.
- **The migration was interrupted or timed out.** The new app may still be importing data. Keep both apps and all migration files. Check your network connection, available storage, and both apps' status in Market. Don't start another migration while the first one is running.
  - If you see `IMPORTED` with `pending: False`, [check your data in the new app](#check-your-data-in-hermes-agent).
  - If you see `IMPORTED` with `pending: True`, wait for the previous command to finish and the new app to finish starting. Check the status again. If it still shows `IMPORTED` with `pending: True`, run the same migration command again to verify the receipt and finish cleanup. This won't import the data again.
- **The new app rejected the import (`REJECTED`).** Open `Data/hermesagent2/migration/result.json` in Files. If you see `previousFailure: native`, check `failedReason` first. If validation fails, the new app tries to restore its pre-migration data. A successful restore doesn't mean the migration succeeded.

  If the new app rejected the import before switching to the imported data, fix the reported problem, then upgrade the new app or restart it once. Check the status again. The app won't retry automatically. Only when you see `FRESH` with `pending: False` should you back up both apps again, then start and confirm a new migration with Lares or Olares CLI.
- **The import is rejected again or you see `Receipt mismatch`.** Stop retrying and keep all migration files. A receipt mismatch means the migration script couldn't verify that the result belongs to this migration. Contact support and share only the failed step and status. Keep archives, keys, and full logs private.

## Switch back or roll back

Switching back to the legacy app keeps the data in both apps unchanged. Rolling back the migration restores the data and settings the new app had before migration, and you can't migrate again afterwards.

### Switch back to the legacy app

If you prefer the legacy app and still have it installed with its original data, you can switch back in Market without undoing the migration.

When you reopen the legacy app, you'll see the data it had before migration. Any changes you make in one app after migration stay in that app and don't sync to the other.

1. Open Market, go to **My Olares**, and stop the new **Hermes Agent** app.
2. Once the new app shows **Stopped**, start the legacy app.

### Roll back the migration

If you want to keep using the new app and recover the data replaced during migration, use Lares or Olares CLI to roll back the migration.

- **Rollback restores** the chats, memories, skills, and assistant settings you had in the new app before migration.
- **Rollback doesn't restore** sandbox packages, your Olares CLI sign-in status, or app settings in Olares Settings to their pre-migration state.

:::warning You can't migrate again after rollback
When you roll back, Hermes archives the imported data and any changes you made after migration. To protect this archive, the migration tool blocks further imports. Contact support if you need to migrate again.
:::

1. Back up the new app's `Data/hermesagent2/` folder in Files and keep the legacy app stopped.
2. Choose one way to preview the rollback.

   - In a new Lares chat, send the following prompt.

     ```text
     Restore Hermes Agent (hermesagent2) to its state before the transfer. Preview the rollback using the destination's Market instructions and show a native single-choice confirmation card. Wait for my selection.
     ```

   - For Olares CLI, run the following command in the [migration tool's `scripts` folder](#option-2-use-olares-cli).

     ```bash
     python3 migrate.py hermes rollback
     ```

     The terminal shows the current migration status and a rollback preview. In this example, `IMPORTED` means the previous migration completed. The rollback hasn't started yet.

     ```text
     Status: IMPORTED pending: False
     ...
     Source: Hermes Agent (Legacy) hermesagent <version> stopped
     Target: Hermes Agent hermesagent2 <version> stopped
     ...
     Restore pre-import target and archive all post-import changes.
     Type ROLLBACK hermesagent2 to proceed, Enter to cancel >
     ```

3. Check that the rollback will restore **Hermes Agent** (`hermesagent2`) to its pre-migration state. Confirm or cancel within 10 minutes.
   - In Lares, select **Confirm rollback** or **Cancel**, then click **Submit**.
   - In the terminal, type `ROLLBACK hermesagent2` and press **Enter** to confirm. Press **Enter** alone to cancel.
4. Wait for the rollback to finish. If you're using Olares CLI, the terminal displays the following message when the rollback succeeds.

   ```text
   ROLLED_BACK {}
   Pre-import target restored. Changes since import are archived in agent/rolled-back.
   ```

5. In Market, check that the new app is running and the legacy app is stopped. Open the new app and verify that your previous data and settings have been restored.

   Keep the archived data and settings in `Data/hermesagent2/agent/rolled-back/`.
