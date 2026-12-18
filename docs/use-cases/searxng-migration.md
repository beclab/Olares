---
outline: [2, 3]
description: Learn how to migrate SearXNG from the old architecture to the new shared app architecture in Olares 1.12.6.
head:
  - - meta
    - name: keywords
      content: Olares, SearXNG, migration, shared app, Olares 1.12.6
app_version: "1.1.15"
doc_version: "1.1"
doc_updated: "2026-12-11"
---

# Migrate SearXNG to the new architecture

This guide applies to the legacy SearXNG app installed before Olares 1.12.6. Moving from that app to the new shared app architecture requires reinstalling SearXNG and restoring your browser preferences.

For a new installation or an existing installation on the new architecture, see [Use SearXNG for web search](searxng.md).

## Learning objectives

In this guide, you will learn how to:

- Back up and restore your SearXNG browser preferences.
- Replace the legacy app and reconnect applications that use it.
- Remove legacy app data after migration.

## Before you begin

Complete this migration as an Olares administrator after upgrading to Olares 1.12.6 or later.

SearXNG saves browser preferences, such as language, theme, enabled search engines, and plugins, in cookies. Each member who wants to preserve these preferences should copy the preferences hash from their own browser before the administrator uninstalls the legacy app.

Record any server configuration you have customized separately. Uninstalling the shared app temporarily interrupts search for applications that use it.

:::tip Preferences hash
The preferences hash is an encoded string that contains your SearXNG browser preferences. Copy the hash and paste it into the new app to restore your preference settings.
:::

## Migrate your preference settings

1. Back up your preferences hash.

   a. Open the previously installed SearXNG app.

   b. Go to **Preferences** > **Cookies**.

   c. Scroll down to the **Copy preferences hash** section, copy the hash code, and save it.

   ![Copy SearXNG preferences hash](/images/manual/use-cases/searxng-copy-preferences-hash.png#bordered)

2. Uninstall the previously installed SearXNG app. When prompted, do not select **Also remove all local data**.
3. Install the new SearXNG app.

   a. Open Market and search for "SearXNG".

   b. Click the app card to open the app details page.

   c. Check the **Information** panel. The **Compatibility** field shows `Olares >=1.12.6-0` for the new version.

   d. Click **Get**, then **Install**, and wait for installation to complete.

4. Restore your preferences.

   a. Open the new SearXNG app.

   b. Go to **Preferences** > **Cookies**.

   c. Scroll down to the **Insert copied preferences hash (without URL) to restore** section.

   d. Paste the hash code you saved earlier, and then click **Save**.

Your SearXNG browser preferences are now migrated to the new app.

## Reconnect applications

[Copy the new SearXNG endpoint](searxng.md#connect-ai-applications) and update applications that still use the old address. For Lares, update the SearXNG provider in Router. For applications that connect directly, update their SearXNG URL. Run a search in each connected application before removing legacy data.

## Clean up legacy data

After you confirm the migration is successful and the new app works as expected, you can manually delete the legacy app data folder to free up disk space. Open Files, go to **Application** > **Data** > **searxngv2**, and delete the folder.

## Learn more

- [Use SearXNG for web search](searxng.md): Search, configure defaults, and connect AI applications.
- [Shared applications](../manual/olares/market/shared-apps.md): Understand the new shared app architecture.
