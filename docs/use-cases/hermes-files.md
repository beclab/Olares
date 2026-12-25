---
outline: [2, 3]
description: Analyze uploaded files, download results, and give Hermes Agent access to files in Home or on external storage.
head:
  - - meta
    - name: keywords
      content: Olares, Hermes Agent, file analysis, file upload, external storage, CSV
app_version: "1.0.4"
doc_version: "1.0"
doc_updated: "2026-12-25"
---

<script setup>
import { withBase } from 'vitepress'
</script>

# Work with files in Hermes Agent

Upload a file to ask Hermes about its contents without sharing the rest of the folder. To work with files already on Olares, you can give Hermes direct access to Home or external storage.

## Learning objectives

- Ask questions about an uploaded file and download the results.
- Give Hermes access to files in Home or on external storage.

## Prerequisites

- Olares 1.12.8 or later.
- [Hermes Agent](hermes.md#install-hermes-agent) installed and ready for [browser chat](hermes.md#option-1-browser-chat).

## Upload a file to Hermes Agent

Hermes can answer questions about a file, summarize its contents, or analyze the data. You can view the results in the chat or ask Hermes to save them in a file you can download.

You can use your own file or download <a :href="withBase('/examples/hermes/expenses.csv')" download>expenses.csv</a> to follow along. In this example, you'll ask Hermes to break down December spending by category.

1. In a browser chat, click **Attachments** in the lower-right corner.
2. Click **Choose File**, select your file, then click **Upload to sandbox**. Each file can be up to 8 MiB.
3. Click **Copy path**, then **Close** to return to the chat.
4. Paste the path into your message and tell Hermes what you need. To download the results later, ask Hermes to save them in the same folder, as in the following example.

   ```text
   How much did I spend in December according to /home/sandbox/workspace/exchange/expenses.csv?
   Break it down by category and tell me where I spent the most.
   Save the totals by category as /home/sandbox/workspace/exchange/spending-summary.csv.
   Leave the original file unchanged.
   ```

5. If **Approval needed** appears, review the command and click **Run**.
6. Review the results in the chat.

   ![Hermes shows December spending by category and the path to spending-summary.csv in the chat](/images/manual/use-cases/hermes-spending-summary.jpg#bordered)

7. (Optional) To download the result, open **Attachments**, enter the file name under **Retrieve a generated file**, and click **Download**. In this example, the file name is `spending-summary.csv`.

You can reuse files in the exchange folder in any chat on the same Hermes instance without uploading them again.

<span id="create-and-reuse-a-skill"></span>If you often analyze similar files, you can [save the steps as a skill](hermes.md#create-and-reuse-a-skill) and reuse them in a new chat.

## Access local files on Olares

Hermes can work with files in **Home** and on storage devices connected to Olares, such as USB drives listed under **External** in Files.

Direct access is off by default. Enabling access to **Home** or **External** lets Hermes read and write all files in that location, including its subfolders. You can't limit access to a single subfolder.

1. In Olares Settings, go to **Applications** > **Hermes Agent** > **Manage environment variables**.
2. Find the environment variable for the directory you want to access. This example uses `ALLOW_HOME_DIR_ACCESS`.

   | Directory in Files | Environment variable | Path to use in chat |
   | --- | --- | --- |
   | **Home** | `ALLOW_HOME_DIR_ACCESS` | `/home/userdata/home/` |
   | **External** | `ALLOW_EXTERNAL_DIR_ACCESS` | `/home/userdata/external/` |

3. Click <i class="material-symbols-outlined">edit_square</i> next to the variable, select `true`, and click **Confirm**.
4. Click **Apply** and wait for Hermes Agent to restart.
5. In a browser chat, give Hermes the path from the table and ask about a folder in that location. This example uses **Home** > **Documents** > **Travel**. Replace the folder names with your own.

   ```text
   My Home folder in Olares Files is at /home/userdata/home/
   What's taking up the most space in my Travel folder under Documents?
   Show the file count and total size by file type. Skip subfolders.
   ```

6. If **Approval needed** appears, review the command and click **Run**.
7. Review the results in the chat.
