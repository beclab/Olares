---
outline: [2, 3]
description: Set up Multica on Olares and connect Claude Code or Codex CLI running on Olares or your computer, with your choice of model provider.
head:
  - - meta
    - name: keywords
      content: "Olares, Multica, Claude Code, Codex CLI, model providers, runtime"
app_version: "0.1.5"
doc_version: "2.0"
doc_updated: "2026-12-16"
---

# Set up Multica on Olares

Multica is a shared workspace for people and AI agents. You can chat with an agent, assign it an issue, and follow its progress and results in the workspace.

## Install and sign in

Multica requires Olares 1.12.7 or later.

1. Configure the [SMTP settings](../developer/develop/app-env-vars.md#smtp-settings) in Olares [system environment variables](../manual/manage-system-env.md) to send sign-in codes. Multica uses these settings by default.
2. Install Multica from Market.
3. Open Multica and sign in with the code sent to your email address. Follow the prompts to [create a workspace](https://multica.ai/docs/workspaces), or open one you have already joined.

## Choose where tasks run

A Multica runtime pairs an execution environment with a coding tool, such as Claude Code or Codex CLI. The Multica daemon runs in that environment and starts the tool to execute tasks.

| Execution environment | Prepare the coding tool | Where to run the Multica commands below |
| --- | --- | --- |
| An app on Olares | Install Claude Code or Codex CLI from Market. | Open that app from Launchpad and use its web terminal. |
| Your computer | Use your existing Claude Code or Codex CLI installation, or follow [Install AI coding tools](https://multica.ai/docs/install-agent-runtime). | Use a terminal on that computer, under the same user account as the coding tool. |

Install and run the Multica daemon alongside the selected tool. Separate Olares apps have separate environments, so a daemon installed in the Claude Code app does not discover Codex in the Codex CLI app.

:::info Runtime on your computer
Enable [LarePass VPN](../manual/larepass/private-network.md#enable-vpn-on-larepass) on that computer before connecting the CLI to Multica's internal API entrance. Keep the computer awake and VPN connected while tasks run.
:::

## Choose a model connection

Claude Code and Codex CLI can connect to models running on Olares, on your computer, or in the cloud. Configure the model in the tool's execution environment. An existing working connection can be reused.

| Coding tool | Setup for the Olares app | Provider configuration |
| --- | --- | --- |
| Claude Code | [Local model through Router](claude-code.md#connect-using-a-local-model) or [Claude subscription](claude-code.md#connect-using-an-anthropic-subscription) | [Anthropic account or API key](https://code.claude.com/docs/en/authentication#log-in-to-claude-code), or [a model gateway](https://code.claude.com/docs/en/llm-gateway-connect) |
| Codex CLI | [Local model through Router](codex-cli.md#connect-with-a-local-model), [ChatGPT](codex-cli.md#connect-with-chatgpt), or [OpenAI API key](codex-cli.md#connect-with-an-openai-api-key) | [ChatGPT or OpenAI API key](https://developers.openai.com/codex/auth), or [a custom model provider](https://developers.openai.com/codex/config-advanced#custom-model-providers) |

:::info Local or cloud through Router
When using Router's `default-chat`, the model comes from [**Default models** > **Chat**](olares-router.md#choose-a-default-system-name). It can be a local model or a cloud model connected to Router.
:::

## Connect the runtime to Multica

Use the terminal chosen under [Choose where tasks run](#choose-where-tasks-run). Complete the coding tool's sign-in or model setup, then exit its chat interface to return to the shell.

### Install and sign in to the CLI

1. Install the Multica CLI where the coding tool runs. In an Olares app's web terminal or on your macOS/Linux computer, run:

   ```bash
   curl -fsSL https://raw.githubusercontent.com/multica-ai/multica/main/scripts/install.sh | bash
   export PATH="$HOME/.local/bin:$PATH"
   multica version
   ```

   On Windows, use the [Windows installation instructions](https://multica.ai/docs/cli#installation).

2. In Olares, open **Settings** > **Applications** > **Multica** > **Entrances**. Open each entrance below and copy its **Endpoint**.

   | Entrance | CLI setting |
   | --- | --- |
   | **Multica** | `app_url` |
   | **Multica API** | `server_url` |

3. Replace the example URLs with the corresponding full HTTPS endpoints, then run in the same terminal:

   ```bash
   multica config set app_url "https://web.example.com"
   multica config set server_url "https://api.example.com"
   ```

4. In your Multica instance on Olares, [create a personal access token](https://multica.ai/docs/auth-tokens#personal-access-tokens). Copy the full token before closing the dialog.
5. Return to the terminal. Run the login command and paste the Multica token when prompted, then check the account and server address:

   ```bash
   multica login --token=
   multica auth status
   ```

### Start the runtime

1. Start the daemon in the same environment. Replace `My runtime` with a name such as `Olares Claude Code` or `My Mac`. This example runs one task at a time.

   ```bash
   multica daemon start --device-name "My runtime" --max-concurrent-tasks 1
   multica daemon status
   ```

2. In Multica, open **Runtimes** and find the device name you chose. Check that the selected tool, Claude Code or Codex, shows **Online**.
3. Follow [Create and configure an agent](https://multica.ai/docs/agents-create#creation-flow) and select that runtime. Leave **Model** blank to use the tool's configured default. Selecting a model overrides the model name for that agent.

:::tip Keep the runtime available
The daemon runs in the background, so you can close the terminal. Restarting its Olares app or rebooting your computer stops it. Run the startup command again to reconnect. For automatic startup on your computer, see [Start at login](https://multica.ai/docs/daemon-runtimes#start-at-login).
:::

## FAQs

### Why didn't the sign-in code arrive?

Check your spam folder. In [Multica's application environment variables](../manual/olares/settings/manage-app-env.md#edit-an-application-specific-variable), confirm that `USE_SYSTEM_SMTP_SETTINGS` is enabled. Check that `OLARES_USER_SMTP_ENABLED` is `true` and that the [system SMTP settings](../developer/develop/app-env-vars.md#smtp-settings) match your mail provider. Apply any changes, then request a new code.

### Why does CLI login fail?

Check that `server_url` points to the **Multica API** HTTPS endpoint and that the token was created in your Multica instance on Olares. A Router key or model provider key cannot replace the Multica token. For a CLI running on your computer, check LarePass VPN, then run `multica login --token=` again.

### Why is my coding tool missing from Runtimes?

The daemon must run in the same environment and user account where the tool is installed and configured. Follow [Check tool detection](https://multica.ai/docs/install-agent-runtime#confirm-the-daemon-can-find-the-command), then run `multica daemon restart` in that environment to detect it again.

### Why is the runtime offline?

In the terminal where you installed the daemon, run `multica daemon status`. Use `multica daemon logs -f` to read its logs. If it has stopped, repeat the command in [Start the runtime](#start-the-runtime). For a runtime on your computer, also check that the computer is awake and LarePass VPN is connected.

## Learn more

- [Chat with agents](https://multica.ai/docs/chat)
- [Assign issues to agents](https://multica.ai/docs/assigning-issues)
- [Delegate work with squads](https://multica.ai/docs/squads)
- [Supported coding tools and their model sources](https://multica.ai/docs/providers#model-sources)
