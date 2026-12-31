---
outline: [2, 3]
title: Work with files in OpenClaw
description: Upload a file to OpenClaw, analyze its contents, and download the results. Give OpenClaw direct access to files in Home or on external storage in Olares.
head:
  - - meta
    - name: keywords
      content: Olares, OpenClaw, file analysis, file upload, CSV, download, external storage, file permissions
app_version: "3.0.0"
doc_version: "1.0"
doc_updated: "2026-12-30"
---

<script setup>
import { withBase } from 'vitepress'
</script>

# Work with files in OpenClaw

Upload a file to ask OpenClaw about its contents without sharing the rest of the folder. To work with files already on Olares, you can give OpenClaw direct access to Home or external storage.

## Learning objectives

- Analyze an uploaded file and download the results.
- Grant and revoke access to files in Home or on external storage.

## Prerequisites

- Olares 1.12.8 or later.
- [OpenClaw](openclaw.md#install-openclaw) installed and ready for [browser chat](openclaw.md#chat-with-openclaw) with a model that supports tool calls.

## Upload a file to OpenClaw

OpenClaw can answer questions about a file, summarize its contents, or analyze the data. You can review the results in chat or ask OpenClaw to save them in a file you can download.

Use your own file or download <a :href="withBase('/examples/openclaw/picnic-rsvp.csv')" download="picnic-rsvp.csv">picnic-rsvp.csv</a> to follow along. In this example, you'll use a sample signup sheet to plan lunch for a picnic.

1. In a browser chat, click **Attachments** in the lower-right corner.
2. Click **Choose File**, select your file, then click **Upload to sandbox**. Each file can be up to 8 MiB.
3. Click **Copy path**, then **Close** to return to the chat.
4. Paste the path into your message and tell OpenClaw what you need.

   ```text
   I'm ordering lunch for our picnic. How many adults and children
   are coming, and how many vegetarian and dairy-free meals do we need?
   Only count families who said yes.

   /home/sandbox/workspace/exchange/picnic-rsvp.csv
   ```

5. Review the results in the chat. If you see `Couldn't read` while OpenClaw is still working, wait for the final reply. OpenClaw might try another way to read the file.

6. Ask a follow-up question to see the breakdown by family and find out who still needs to reply.

   ```text
   Can you put the confirmed families and their meal counts in one
   table, with a total at the bottom? Below it, list only the families
   whose RSVP is still pending.
   ```

   ![OpenClaw shows meal counts for six confirmed families, totals for the picnic, and the family that hasn't replied yet](/images/manual/use-cases/openclaw-picnic.png#bordered)

7. To share the results with the caterer, ask OpenClaw to save them in the same folder as the uploaded file.

   ```text
   Can you save a CSV for the caterer? Include one row per confirmed
   family and a total row, with the counts for adults, children,
   vegetarian meals and dairy-free meals.
   Save it as picnic-meals.csv in the same folder as the original.
   ```

8. Once OpenClaw saves the file, open **Attachments**. Under **Retrieve a generated file**, enter just the file name, such as `picnic-meals.csv`, and click **Download**.

All chats in the same OpenClaw instance share the files in `/home/sandbox/workspace/exchange/`. To reuse an uploaded or generated file, click **New session** and include its path in your message.

## Access local files on Olares

OpenClaw can work with files in **Home** or on a storage device listed under **External** in Files. For example, you can check which files take up the most space before backing up your photos.

:::warning Scope of access
Direct access is off by default. Enabling access to **Home** or **External** lets OpenClaw read and write all files in that location. You can't limit access to a single subfolder.
:::

1. In Olares Settings, go to **Applications** > **OpenClaw** > **Manage environment variables**.
2. Find the variable for the location you want to use. This example uses `ALLOW_HOME_DIR_ACCESS`.

   | Location in Files | Environment variable | Path to use in chat |
   | --- | --- | --- |
   | **Home** | `ALLOW_HOME_DIR_ACCESS` | `/home/userdata/home/` |
   | **External** | `ALLOW_EXTERNAL_DIR_ACCESS` | `/home/userdata/external/` |

3. Click <i class="material-symbols-outlined">edit_square</i> next to the variable, select `true`, and click **Confirm**.
4. Click **Apply** and wait for OpenClaw to restart.
5. In a browser chat, ask about a folder using the path from the table. This example uses **Home** > **Pictures** > **Picnic Photos**. Replace the folder names with your own.

   ```text
   I'm backing up my picnic photos. Which five files in this folder
   take up the most space, and how much space do they use in total?
   Leave all files unchanged.

   /home/userdata/home/Pictures/Picnic Photos/
   ```

6. Review the file names and sizes in the chat.
7. To revoke access, set the same variable to `false`, click **Confirm**, then **Apply**. Wait for OpenClaw to restart.
