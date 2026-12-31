---
outline: [2, 3]
description: Search for skills, review them before installing, and enable optional plugins such as QQ Bot in Hermes Agent on Olares.
head:
  - - meta
    - name: keywords
      content: Olares, Hermes Agent, skills, plugins, QQ Bot, Terminal
app_version: "3.0.1"
doc_version: "1.0"
doc_updated: "2026-12-31"
---

# Manage Hermes Agent skills and plugins

A skill gives Hermes instructions for a recurring task, such as planning trips based on your family's preferences. A plugin connects Hermes to a tool or service.

## Learning objectives

- Find, review, and install a skill.
- Install and enable a plugin, then check its status.

## Prerequisites

- Olares 1.12.8 or later.
- [Hermes Agent](hermes.md#install-hermes-agent) installed on Olares.

## Install a skill

1. In a Hermes chat, expand the right sidebar, click **+**, and select **Terminal**.

   If you're already chatting with Hermes in the terminal, enter `/exit` to return to the shell.

2. Check which skills are already installed.

   ```bash
   hermes skills list
   ```

3. Search for a skill by keyword. This example uses `csv` to find skills for working with CSV files.

   ```bash
   hermes skills search csv
   ```

4. Copy the skill ID from the search results. Replace `SKILL_ID` with that ID to review the skill's instructions before installing it.

   ```bash
   hermes skills inspect SKILL_ID
   ```

5. If you trust the source and the instructions match your task, install the skill using the same ID.

   ```bash
   hermes skills install SKILL_ID
   ```

6. Run `hermes skills list` again and check that the skill appears in the list.

## Install and enable a plugin

On a fresh installation, Google Gemini, Hermes Mobile, QQ Bot, and Weixin are disabled by default. The following steps use QQ Bot as an example.

1. In a Hermes chat, expand the right sidebar, click **+**, and select **Terminal**.

   If you're already chatting with Hermes in the terminal, enter `/exit` to return to the shell.

2. Check the current plugin status.

   ```bash
   hermes plugins list
   ```

3. If QQ Bot is disabled, install and enable it.

   ```bash
   hermes plugins install qqbot --enable
   ```

4. Run `hermes plugins list` again and check that QQ Bot is enabled.

   Before you can exchange messages with Hermes on QQ, you still need to configure the bot account.

## Learn more

- [Create and reuse a skill](hermes.md#create-and-reuse-a-skill)
- [Manage Olares with Hermes Agent](hermes-olares-skills.md)
- [Hermes Agent skills documentation](https://hermes-agent.nousresearch.com/docs/user-guide/features/skills)
