---
outline: [2, 3]
title: Manage skills and plugins in OpenClaw
description: Check which skills OpenClaw can use, install a skill from ClawHub or upload your own, and configure plugins on Olares.
head:
  - - meta
    - name: keywords
      content: Olares, OpenClaw, skills, ClawHub, plugins, meeting notes, grocery list, SKILL.md
app_version: "3.0.2"
doc_version: "1.0"
doc_updated: "2026-12-31"
---

<script setup>
import { withBase } from 'vitepress'
</script>

# Manage skills and plugins in OpenClaw

A skill gives OpenClaw instructions for a recurring task, such as turning meeting notes into a list of decisions and action items. A plugin connects OpenClaw to a tool or service, such as SearXNG for web search.

## Learning objectives

- Check which skills are available and identify missing requirements.
- Install a skill from ClawHub or upload your own skill.
- Use a skill in chat.
- Check plugin status and change plugin settings.

## Prerequisites

- Olares 1.12.8 or later.
- [OpenClaw](openclaw.md#install-openclaw) installed and ready for [browser chat](openclaw.md#chat-with-openclaw) with a model that supports tool calls.

## Check available skills

OpenClaw comes with a set of skills. Before installing another one, check whether you already have a skill for the task.

1. Open **OpenClaw CLI (SSH)** from Launchpad.
2. List the installed skills and their descriptions.

   ```bash
   openclaw skills list
   ```

3. Find a skill that matches your task and check its **Status**.

   - `ready` means the skill meets its requirements.
   - For skills marked `needs setup`, run the following command and look under **Missing requirements**.

     ```bash
     openclaw skills check
     ```

4. For details about a specific skill, run the following command. Replace `blogwatcher` with the name from the **Skill** column.

   ```bash
   openclaw skills info blogwatcher
   ```

5. Check the command output.

   - **Visible to model**: `yes` means OpenClaw can find the skill in chat.
   - **Requirements**: Look for missing requirements marked with `✗`. For example, `Binaries: ✗ blogwatcher` means you need to install the `blogwatcher` command-line tool.

If a skill needs a command to run in chat, [install it in the SSH sandbox](openclaw-sandbox-tools.md#install-dependencies-in-the-sandbox).

## Install a skill

If you already have a skill folder, [upload it through Files](#upload-a-skill-manually). Otherwise, search [ClawHub](https://clawhub.ai/) for a skill that fits your task.

### Install a skill from ClawHub

This example uses `meeting-notes-to-actions` to organize notes from a picnic planning meeting.

1. In **OpenClaw CLI (SSH)**, search for a skill by task.

   ```bash
   openclaw skills search "meeting notes"
   ```

2. Review the descriptions and check the publisher. Several skills can have the same name. Use the full identifier at the start of the result, including the publisher, to install the one you want.

   ```bash
   openclaw skills install @manteclaw/meeting-notes-to-actions
   ```

3. Review the **ClawHub Security Audit**. If you trust the skill and want to install it, type `y` at **Proceed with installation?** and press **Enter**.
4. When the terminal shows `Installed`, check that the skill is **Ready** and **Visible to model** is `yes`.

   ```bash
   openclaw skills info meeting-notes-to-actions
   ```

### Upload a skill manually

OpenClaw looks for a `SKILL.md` file inside each skill folder in its workspace. This example uses `grocery-aisles` to group groceries by supermarket section so you can pick up chilled and frozen items last.

1. On your computer, prepare your skill folder. To try the example, create a folder named `grocery-aisles` and save <a :href="withBase('/examples/openclaw/grocery-aisles/SKILL.md.txt')" download="SKILL.md">SKILL.md</a> directly inside it.
2. Open Files from Launchpad and go to **Data** > **openclaw** > **agent** > **live** > **workspace** > **skills**. If the `skills` folder doesn't exist, create it under `workspace` and open it.
3. Drag the entire skill folder from your computer into Files. For this example, you should see `grocery-aisles/SKILL.md` inside `skills`.
4. In **OpenClaw CLI (SSH)**, run the following command to check that the skill is **Ready** and **Visible to model** is `yes`. Replace `grocery-aisles` with the name of your skill if you uploaded your own.

   ```bash
   openclaw skills info grocery-aisles
   ```

## Use a skill in chat

OpenClaw can select a skill based on your request. You can describe what you need without naming the skill.

1. Open **OpenClaw** from Launchpad and click **New session**.
2. Describe your task. Try the example for the skill you installed.

   - For `meeting-notes-to-actions`, ask for a recap of the picnic planning meeting.

     ```text
     Can you turn these meeting notes into a short recap for our picnic team?

     We agreed on Saturday at noon in Riverside Park. Maya will book the
     picnic tables by Tuesday. Ben will order lunch by Friday. We still
     need a rain plan. Someone suggested the community center, but we
     haven't decided yet.
     ```

   - For `grocery-aisles`, ask OpenClaw to organize your shopping list.

     ```text
     Can you organize my grocery list so I don't have to keep walking
     back and forth at the supermarket?

     Ice cream, 2 apples, dish soap, a loaf of bread, yogurt, a bag
     of rice, 3 more apples, and frozen peas.
     ```

3. Look for `Read skill` followed by the skill name in the chat to see which skill OpenClaw used.
4. Review the reply. In the meeting recap, the rain plan should still be an open question. In the shopping list, look for a single entry for five apples and a separate section for frozen items at the end.

## Review and update plugin settings

If a service moves to a new address or you replace an API key, update the plugin so OpenClaw can reconnect. The following example shows how to change the address of a SearXNG instance you already use for web search.

1. In **OpenClaw CLI (SSH)**, list the plugins.

   ```bash
   openclaw plugins list
   ```

2. Find the plugin by its **ID**, such as `searxng`, and check its **Status** to see whether it's enabled.
3. Open the plugin configuration wizard.

   ```bash
   openclaw configure --section plugins
   ```

4. At **Select plugin to configure**, type part of the plugin name, select the plugin, and press **Enter**. For SearXNG, select `@openclaw/searxng-plugin`.
5. Follow the prompts to update the connection settings. For SearXNG, [copy the new endpoint](openclaw-web-access.md#get-the-searxng-endpoint) and paste it in place of the current **SearXNG Base URL**.
