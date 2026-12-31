---
outline: [2, 3]
title: Manage sandbox tools in OpenClaw
description: Allow OpenClaw to use a tool in the SSH sandbox, remove the permission later, and install software that a skill needs.
head:
  - - meta
    - name: keywords
      content: Olares, OpenClaw, SSH sandbox, tool permissions, PDF, skills, dependencies
app_version: "3.0.2"
doc_version: "1.0"
doc_updated: "2026-12-31"
---

# Manage sandbox tools in OpenClaw

When you ask OpenClaw to perform a task in chat, it may use tools or run commands on your behalf. On Olares, these commands run in an isolated environment called the SSH sandbox.

The SSH sandbox and the **OpenClaw CLI (SSH)** terminal have separate file systems. Software you install in the terminal might not be available to OpenClaw in chat.

You can manage which tools OpenClaw can use in the sandbox and install additional software there as needed.

## Learning objectives

- Allow OpenClaw to use a tool in the sandbox and remove that permission later.
- Install software that a skill needs in the sandbox.

## Prerequisites

- Olares 1.12.8 or later.
- [OpenClaw](openclaw.md#install-openclaw) installed and ready for [browser chat](openclaw.md#chat-with-openclaw).

## Allow a tool in the sandbox

If OpenClaw can't use a tool in chat, [check the sandbox permissions](openclaw-common-issues.md#why-can-t-openclaw-use-a-tool-in-chat) first. This example allows OpenClaw to use `pdf` to analyze PDF documents. For a different tool, replace `pdf` with its tool ID.

This change also applies to group chats that use the same sandbox settings. The model must support the tool, and any explicit deny rules still apply.

:::warning Only run commands you trust
The SSH sandbox isolates files but can still access services on your local network. Untrusted commands in the OpenClaw terminal could expose your credentials or change your settings.
:::

1. Open **OpenClaw CLI (SSH)** from Launchpad, run the following command, and save the output so you can undo the change later.

   ```bash
   openclaw config get tools.sandbox.tools.alsoAllow --json
   ```

2. Add `pdf` to the list. The command replaces the entire list, so choose the command that matches the output from step 1.

   - If you see a list, use the following example. The first list contains all the current tools plus `"pdf"`. The list after `--expect-current-json` must match the current list in the same order. If your list differs, update both lists before running the command.

     ```bash
     openclaw config set tools.sandbox.tools.alsoAllow \
       '["web_search","web_fetch","memory_search","memory_get","pdf"]' \
       --strict-json \
       --expect-current-json '["web_search","web_fetch","memory_search","memory_get"]'
     ```

   - If you see `Config path is valid but unset`, create the list with just `pdf`.

     ```bash
     openclaw config set tools.sandbox.tools.alsoAllow '["pdf"]' --strict-json --expect-current-absent
     ```

   If the command reports that the current value has changed, repeat step 1 and update the command to match.

3. Check the configuration and the sandbox permissions.

   ```bash
   openclaw config validate
   openclaw sandbox explain
   ```

4. Look for `pdf` and the tools you kept under `allow`. You don't need to restart the Gateway for this change.

## Remove a tool permission

When you no longer need a tool, remove it from the current list. This preserves any other permissions added since you enabled the tool.

1. In **OpenClaw CLI (SSH)**, get the latest list.

   ```bash
   openclaw config get tools.sandbox.tools.alsoAllow --json
   ```

2. Use the current list after `--expect-current-json`. In the first list, remove only `"pdf"`. If `pdf` is the only entry, use `'[]'` for the first list.

   ```bash
   openclaw config set tools.sandbox.tools.alsoAllow \
     '["web_search","web_fetch","memory_search","memory_get"]' \
     --strict-json \
     --expect-current-json '["web_search","web_fetch","memory_search","memory_get","pdf"]'
   ```

3. Run `openclaw config validate` and `openclaw sandbox explain` again. Check that `pdf` is no longer listed under `allow` and that the other tools are still there.

## Install dependencies in the sandbox

If a skill reports a missing command in chat, you can ask OpenClaw to install the required tool in the SSH sandbox.

1. [Check the skill's requirements](openclaw-skills.md#check-available-skills) and find the installation command for the missing tool in the skill's instructions.
2. Paste the command into chat and ask OpenClaw to run it in the SSH sandbox. Only install packages you trust.
3. Once the installation finishes, [try the skill again](openclaw-skills.md#use-a-skill-in-chat) to check that it can complete the task.
