---
outline: [2, 3]
description: Run Multica on Olares, connect Codex CLI on your Mac, and turn a vague bug report into an issue your team can investigate.
head:
  - - meta
    - name: keywords
      content: "Olares, Multica, Codex CLI, issue tracking, bug triage, AI agent, runtime"
app_version: "0.1.5"
doc_version: "1.0"
doc_updated: "2026-12-14"
---

# Triage a bug report with Multica and Codex on Olares

A customer says their shopping cart sometimes doubles the quantity of an item. Before anyone can investigate, your team needs to know what the customer did and which details are missing.

Multica keeps the issue, comments, and run history on Olares. You'll connect your Mac as a runtime, the computer where Codex runs, and ask an agent to organize the report. You can complete this exercise without connecting a code repository.

## Learning objectives

- Connect a Mac running Codex CLI to your Multica workspace on Olares.
- Create an agent with instructions for triaging bug reports.
- Assign an issue and review the agent's findings in the issue timeline.

## Prerequisites

- Olares 1.12.7 or later with system SMTP configured to send sign-in codes. Check the `OLARES_USER_SMTP_` variables under **Settings** > **Advanced** > **System environment variables**.
- A Mac with Homebrew, the LarePass desktop client, and a signed-in Codex CLI. Check that `codex` opens in Terminal, then exit Codex.
- An email address where you can receive the verification code.

## Install Multica and create a workspace

1. Open Market, search for "Multica", and click **Get**, then **Install**.
2. Leave **ALLOW_SIGNUP** and **USE_SYSTEM_SMTP_SETTINGS** enabled for the first sign-in. Complete the installation.
3. Open Multica, enter your email address, and sign in with the code sent to your inbox.
4. Follow the prompts to create a workspace. Use `Product support` for this example. If you already belong to a workspace, switch to it instead.

## Connect your Mac to Multica

### Get the two entrance URLs

Both Multica entrances use internal access. On your Mac, sign in to LarePass and follow the desktop instructions below. Keep the VPN connected while the agent works.

<!--@include: ../reusables/larepass-vpn.md#enable-larepass-vpn-->

In Olares, open **Settings** > **Applications** > **Multica** > **Entrances**. Open each entrance and copy its **Endpoint**.

| Entrance | Multica CLI setting | Purpose |
| --- | --- | --- |
| **Multica API** | `server_url` | The CLI and daemon use this address to sign in and receive tasks. |
| **Multica** | `app_url` | Links open the workspace in your browser. |

### Sign in from Terminal

1. In a new Terminal window on your Mac, install the Multica CLI.

   ```bash
   brew install multica-ai/tap/multica
   multica version
   ```

2. Replace both example URLs with the full HTTPS endpoints you copied. Run these commands in the same window before signing in. They update the current Multica CLI profile.

   ```bash
   multica config set server_url "https://api.example.com"
   multica config set app_url "https://web.example.com"
   ```

3. In the Multica web app on Olares, open **Settings** > **API Token**. Create a personal access token, give it a name such as `Support Mac`, and choose an expiration date. Copy the token before closing the dialog. Multica shows it only once.
4. Run the login command and paste the token at the prompt. Keep the terminal private while you paste it.

   ```bash
   multica login --token=
   multica auth status
   ```

5. Check that the account is yours and the server URL matches **Multica API**. If you belong to several workspaces, select the intended workspace in the web app before creating the agent.

### Start the runtime

Run the daemon in the foreground and leave the terminal open.

```bash
multica daemon start --foreground
```

In Multica, open **Team** > **Runtimes**. Wait for your Mac to appear as **Online**. Select it and check that Codex is listed. The daemon runs assigned tasks on this Mac, so keep it awake until the task finishes.

## Create a triage agent

1. Open **Team** > **All agents** and click **New agent**.
2. Select Codex on the Mac you just connected.
3. Enter `Bug triage` in **Name** and add the following **Instructions**.

   ```text
   Work only from the issue description and comments. Separate reported facts from assumptions. List the steps the reporter actually took, the expected and observed results, and up to three follow-up questions. Mark missing details as unknown. Post your findings as an issue comment. Do not edit files or run tests.
   ```

4. Select a model available to Codex. Keep **Access** set to **Only me** and click **Create agent**.

## Assign and review a bug report

1. Click **New issue**. In **Create with agent** mode, select **Bug triage** under **Created by**.
2. Paste the sample report and submit it.

   ```text
   Triage this customer report and leave a comment for support.

   I added one mug to my cart on my phone. The page was slow, so I tapped Add again. The cart showed two mugs. I expected one. This happened twice yesterday, but I couldn't make it happen today.
   ```

3. Open the new issue. Check that **Bug triage** is the assignee. When the agent starts, the issue moves to **In Progress**. Open **Execution log** to follow the run.
4. Read the agent's comment. It should preserve the second tap and the intermittent behavior. The report leaves the browser and the cart quantity after the first tap unknown. A duplicate network request is only one possible explanation.
5. If the agent presents a guess as fact, mention `@Bug triage` in a comment and ask it to separate the evidence from its explanation. Review the revised comment before passing the issue to an engineer.

When you've finished, press **Ctrl+C** in the daemon terminal to disconnect this runtime. Start the daemon again when you want the Mac to pick up more tasks.

## Troubleshooting

### Why didn't the sign-in code arrive?

Check the spam folder and confirm that **USE_SYSTEM_SMTP_SETTINGS** is enabled. In Olares, verify that `OLARES_USER_SMTP_ENABLED` is `true` and that the SMTP server, port, credentials, and sender address match your mail provider's settings. Request a new code after correcting them.

### Why does the web app open while CLI login fails?

Check the VPN on the Mac. Compare `server_url` with the **Multica API** endpoint. Using the web entrance here sends CLI requests to the wrong service. Correct the URL and run `multica login --token=` again.

### Why is Codex missing from the runtime?

In another Terminal window, run `command -v codex`. If it prints no path, make Codex available in your shell and verify that you can start it. Restart the Multica daemon from that shell and check **Team** > **Runtimes** again.

## Learn more

- [Multica CLI installation](https://github.com/multica-ai/multica/blob/v0.14.3/CLI_INSTALL.md)
- [Create and configure an agent](https://multica.ai/docs/agents-create)
- [Multica tutorial](https://multica.ai/docs/tutorial)
