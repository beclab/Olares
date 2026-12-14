---
outline: [2, 3]
description: Turn meeting notes into an action list with Suparagent on Olares. Connect through Router, give a specialist the notes, and review the work your team lead delegates.
head:
  - - meta
    - name: keywords
      content: "Olares, Suparagent, Olares Router, default-chat, Claude Code, AI agents, meeting notes, task delegation"
app_version: "0.0.12"
doc_version: "1.0"
doc_updated: "2026-12-14"
---

# Turn meeting notes into an action list with Suparagent

Suparagent lets you give AI agents different roles and ask a team lead to coordinate their work. In this example, a specialist extracts commitments from meeting notes. The lead checks what still needs a decision and drafts a follow-up message.

## Learning objectives

- Connect Suparagent to the default chat model in Olares Router.
- Give a specialist reusable instructions for reviewing meeting notes.
- Delegate a task through a team lead and check the result against the original notes.

## Prerequisites

- An AMD64 device running Olares 1.12.7 or later.
- A running chat model that supports tool calls and can answer requests through [Olares Router](olares-router.md#choose-a-default-system-name) using `default-chat`.
- Internet access for the initial Claude Code download.

## Install Suparagent

1. Open Router and open **Default models**. Check that the **Chat** row shows **Callable**. If needed, select a chat model that supports tool calls and wait for **Callable**. Keep it running while you install and use Suparagent.
2. Open Market and search for "Suparagent".
3. Click **Get**, then **Install**.
4. Set **OWNER_PASSPHRASE** to a passphrase of at least 10 characters. Save it for signing in to Suparagent.
5. Turn off **LOCAL_TOOLS_ENABLED** for this exercise. The agents only need the notes you paste into chat. Team delegation works with local file and command tools turned off.
6. Complete the installation, open Suparagent, and sign in with your owner passphrase.

On first startup, Suparagent tries to connect to Router and download Claude Code. When the connection succeeds, Suparagent uses `default-chat` without asking you to copy a model URL or API key.

Open **Settings** > **Engines**. Check that the OpenAI-compatible engine shows `default-chat` and that Claude Code is available. You can use the OpenAI-compatible engine for ordinary chat. The team lead in this exercise uses Claude Code to delegate work.

## Create a meeting notes specialist

1. Open **Agents** and click **New agent**.
2. On **Basics**, enter `Notes reviewer` in **Name**.
3. In the instructions field, enter the following text.

   ```text
   Extract each action from the meeting notes. For each action, list the owner and deadline. Use "Unassigned" for a missing owner and "Not set" for a missing deadline. Keep proposals separate from confirmed commitments.
   ```

4. Open **Model & behavior** and select the OpenAI-compatible engine with `default-chat`.
5. Leave **Team lead (Chief of Staff)** unchecked and click **Save**.

## Give the team lead a task

1. Click **New agent** again. Name the agent `Coordinator`. Under **Model & behavior**, select Claude Code as its engine.
2. Select **Team lead (Chief of Staff)** and check **Notes reviewer** in the team member list. Click **Save**.
3. Click **Chat with Coordinator**. Replace any starter text in the message box with the following request and send it.

   ```text
   Delegate the notes below to Notes reviewer. Give the reviewer the full notes. When the review comes back, show me the action list and draft a short follow-up message asking the team to fill in any gaps. Do not send the message.

   Meeting notes
   - Mira will send the revised agenda by Thursday.
   - Leo will check the projector. We didn't agree on a deadline.
   - We need someone to book the room by Friday.
   - We discussed recording the meeting but haven't decided yet.
   ```

4. Open **Team coordination** > **Work**. Find the job assigned to **Notes reviewer**. The lead can finish its first reply while the reviewer is still working.
5. Once the job finishes, return to the Coordinator conversation. The lead continues in the same conversation with the reviewer's findings.

## Review the follow-up

Compare the action list with the original notes. A useful result should preserve both gaps in the assignments.

| Action | Owner | Deadline |
| --- | --- | --- |
| Send the revised agenda | Mira | Thursday |
| Check the projector | Leo | Not set |
| Book the room | Unassigned | Friday |

Recording the meeting is still a proposal. Check that the draft asks Leo for a deadline and asks who can book the room by Friday. If the lead invented an owner or treated recording as a decision, ask it to revise the draft before you share it.

## Troubleshooting

### Why is default-chat missing?

Open Router and check that the chat model is running. If it was unavailable during first startup, restart Suparagent with the model running, then check **Settings** > **Engines** again.

### Why can I chat but not delegate work?

Check that Coordinator uses Claude Code and that Notes reviewer belongs to its team. If the Claude Code download failed, restore internet access and restart Suparagent to retry. If no job appears in **Work**, check that the model behind `default-chat` supports tool calls.

## Before you uninstall Suparagent

:::warning Back up your workspace
Uninstalling Suparagent removes its managed PostgreSQL database, even if you keep the app files. To preserve your agents, conversations, and saved connections, back up both the database and the app data directory, including the encryption key, before uninstalling.
:::

## Learn more

- [Use Olares Router as your AI gateway](olares-router.md)
- [Suparagent teams and delegated work](https://github.com/Anil-matcha/suparagent/blob/v0.8.14/docs/TEAMS.md)
