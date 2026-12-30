---
outline: [2, 3]
description: Give Hermes Agent persistent memory with Hindsight on Olares. Configure models, connect a memory bank, and save and recall facts across conversations.
head:
  - - meta
    - name: keywords
      content: Olares, Hindsight, Hermes Agent, persistent memory, self-hosted, retain, recall
app_version: "0.0.17"
doc_version: "1.2"
doc_updated: "2026-12-30"
---

# Add persistent memory to your agent with Hindsight

Hindsight is an open-source memory service that helps AI agents remember information across conversations. It stores memories on your Olares device and calls models through Router to organize and search them.

This guide uses Hermes Agent to save a fact, retrieve it in a new conversation, and control when memories are saved.

## Learning objectives

In this guide, you will learn how to:

- Prepare the chat and embedding models for Hindsight.
- Connect Hermes Agent to a Hindsight memory bank.
- Save, recall, and manage memories across conversations.

## Prerequisites

- Olares 1.12.8 or later (1.12.7 or later for Hermes Agent (Legacy)).
- Access to [Router](olares-router.md) for local model connections.
- [Hermes Agent](hermes.md) installed and configured to respond to messages.
- The following models:

  | Model type | Model | How to get it |
  | :--- | :--- | :--- |
  | Chat | [Glimmer 1.5 NVFP4 (Basalt)](https://www.olares.com/market/app/market.olares/basaltmuseglimmer15nvfp4) | Install from Market |
  | Embedding | EmbeddingGemma | Install from Market |

## Check model availability

Hindsight needs a chat model to organize memories and an embedding model to search them. Both models must be available through Router before installation.

:::warning Configure embeddings before installation
If the default embedding model is not configured or cannot be called, Hindsight fails to start. Complete the checks below before installing Hindsight.
:::

1. Open Router from Launchpad and go to **Default models**.
2. Set Glimmer 1.5 NVFP4 (Basalt) as the default chat model and EmbeddingGemma as the default embedding model, or confirm they are already selected. Check that both show **Callable**.

   ![Router default models with Muse Glimmer 1.5 and EmbeddingGemma both showing Callable](/images/manual/use-cases/hindsight-router-default-models.png#bordered)

## Install Hindsight

1. Open Market and search for "Hindsight".

2. Click **Get**, then **Install**, and wait for installation to complete.

## Get the Hindsight API URL

Hermes uses the Hindsight API to save and retrieve memories. This API has its own entrance, separate from the web console and Router's model API.

Hindsight connects to Router with its default settings. You do not need to enter a model URL or Router API key. To use other chat or embedding models, see [Change the models Hindsight uses](#change-the-models-hindsight-uses).

1. Go to **Settings** > **Applications** > **Hindsight**. Under **Entrances**, select **Hindsight API** and copy its endpoint URL.

   Your URL will look similar to this example:

   ```text
   https://2b85162e1.laresprime.olares.com
   ```

2. Open **Hermes Agent** from Launchpad. In a chat, expand the right sidebar and click **+** > **Terminal**.

   :::info Hermes Agent (Legacy)
   If you use [Hermes Agent (Legacy)](hermes-legacy.md), open **Hermes CLI** from Launchpad. Enter `/exit` if a chat is already open.
   :::

3. In the terminal, replace the example URL with the endpoint you copied and run the health check.

   ```bash
   export HINDSIGHT_API_URL="https://your-hindsight-api-host"
   curl -fsS "${HINDSIGHT_API_URL%/}/health"
   ```

   Example output:

   ```json
   {"status":"healthy","database":"connected","db_acquire_ms":1.4,"db_pool_waiting":0,"db_pool_in_use":0,"db_pool_max":100,"db_pool_idle":1}
   ```

   The values `"status":"healthy"` and `"database":"connected"` confirm that Hermes can reach the API and Hindsight can connect to its database. For a sign-in page or redirect, see [Troubleshoot login prompts during API health checks](#why-does-the-api-health-check-show-a-login-prompt).

## Connect Hermes Agent

:::warning Automatic memory
Hermes uses one external memory provider at a time. When you select Hindsight, it replaces the current provider and saves conversations by default. Use a non-sensitive example to test the connection. You can [turn off automatic memory](#turn-off-automatic-memory) after setup.
:::

A memory bank groups memories under one ID. By default, the plugin uses a bank named `hermes`. Start with this bank, then [create or select other banks](#manage-memory-banks) when you need to separate projects or share memories between agents.

1. In the same terminal, install the Hindsight plugin.

   ```bash
   hermes plugins install hindsight
   ```

2. When prompted to enable the plugin, type `y` and press **Enter**.
3. Start the memory setup wizard:

   ```bash
   hermes memory setup
   ```

4. Use the arrow keys to navigate the wizard and **Space** or **Enter** to select an option. Configure the following settings:

   | Setting   | Action   |
   |:-----------|:---------|
   | Memory provider setup | Select **hindsight**  |
   | Select mode   | Select **Local External**   |
   | Hindsight API URL   | Paste the [Hindsight API URL](#get-the-hindsight-api-url). |
   | API key | Press **Enter** to skip. |
   | Starter memory template | Select a template that suits your needs, or select **Blank** to start with an empty memory bank. |

5. Check which memory provider is active.

   ```bash
   hermes memory status
   ```

   Verify that the output lists `hindsight` and shows `Status: available`.

## Check that Hermes saves memories

1. Run `hermes` in the terminal to start a new chat. Send the following message.

   ```text
   I develop and deploy applications on Olares.
   ```

2. Open Hindsight from Launchpad, select the `hermes` memory bank, and wait for the fact to appear. This confirms that Hermes has saved it through Hindsight.

   ![The fact saved automatically by Hermes in the hermes memory bank](/images/manual/use-cases/hindsight-hermes-auto-saved-memory.png#bordered)

3. In the terminal, enter `/exit` and run `hermes` again. Ask "Where do I develop and deploy applications?" Check that the reply mentions Olares.

## Control how Hermes saves and recalls memories

### Turn off automatic memory

To save and recall information only on request, edit the Hindsight settings for your Hermes profile.

1. Open Files and go to **Data**. For the default profile, open the file for your version of Hermes.

   | App | File |
   | --- | --- |
   | Hermes Agent | `hermesagent2/agent/live/hindsight/config.json` |
   | Hermes Agent (Legacy) | `hermesagent/home/hindsight/config.json` |

2. Set `auto_retain` and `auto_recall` to `false`. Add either field if missing. Keep the other settings unchanged.
3. Save the file. In the terminal, enter `/exit` and run `hermes` again to load the changes.

### Save and recall memories manually

1. To save a fact or preference, ask Hermes to use `hindsight_retain`:

   ```text
   Use hindsight_retain to remember that I deploy applications on Olares and prefer self-hosted services.
   ```

2. To retrieve information in a later conversation, ask Hermes to use `hindsight_recall`:

   ```text
   Use hindsight_recall to find which platform I use to deploy applications.
   ```

3. To get advice based on your saved preferences, ask Hermes to use `hindsight_reflect`:

   ```text
   Use hindsight_reflect to suggest what I should prioritize when choosing a deployment platform, based on my saved preferences.
   ```

4. Open Hindsight and select the bank configured for Hermes, which is `hermes` by default. Check that your deployment preference appears in the bank.

To resume automatic memory, set both fields to `true` and restart the terminal chat.

## Manage memory banks

Use separate banks for different projects or users. Connect agents to the same bank to share memories.

### Create a memory bank

1. Open Hindsight from Launchpad.
2. Create a bank named `hermes-personal` for Hermes Agent.

   ![Creating the hermes-personal memory bank in Hindsight](/images/manual/use-cases/hindsight-create-bank.png#bordered)

3. Copy the bank ID, `hermes-personal`, for the [Hermes configuration](#choose-the-bank-hermes-uses).

### Choose the bank Hermes uses

1. Open the [Hindsight configuration file](#turn-off-automatic-memory) for your version of Hermes.
2. Set `bank_id` to `"hermes-personal"` and `bank_id_template` to `""` so Hermes uses the same bank across conversations. Keep the other settings unchanged.
3. Save the file. Enter `/exit` and run `hermes` again. [Save a fact](#save-and-recall-memories-manually) and check that it appears in `hermes-personal`.

## Change the models Hindsight uses

To change models for all apps that use `default-chat` or `default-embedding`, select another chat or embedding model on Router's **Default models** page. Hindsight follows these defaults without further changes.

To change only Hindsight, get the full model name from Router's **How to call this model** window. Find chat models under **LLM** and embedding models under **Tools**. See [Get connection details from Router](olares-router.md#get-connection-details-from-router).

You can also connect Hindsight to another OpenAI-compatible service. The base URL is shared by chat and embedding requests, so the endpoint must support both.

1. Open **Settings** > **Applications** > **Hindsight**.
2. Click **Manage environment variables** and update the following values as needed:

   | Environment variable | Default | What to enter |
   | --- | --- | --- |
   | `HINDSIGHT_API_LLM_BASE_URL` | Empty. The app generates your Router URL. | Keep empty for Router, or enter another OpenAI-compatible base URL. |
   | `HINDSIGHT_API_LLM_MODEL` | `default-chat` | The full chat model name from Router or your model service. |
   | `HINDSIGHT_API_EMBEDDINGS_MODEL` | `default-embedding` | The full embedding model name from Router or your model service. |
   | `HINDSIGHT_API_LLM_API_KEY` | Empty. The app supplies `not-required`. | Keep empty for Router, or enter the API key required by your model service. |

3. Click **Confirm**, then **Apply**.

To use Router's defaults again, restore the values in the **Default** column.

## Connect OpenClaw or OpenCode

You can also connect [OpenClaw](openclaw.md) or [OpenCode](opencode.md) running on Olares to the same Hindsight service. Use the [Hindsight API URL](#get-the-hindsight-api-url), and check the plugin's compatibility requirements before installation.

A Hindsight API token, when required, authenticates the agent to Hindsight. It is separate from a Router API key or an Olares login password.

### Connect OpenClaw

The plugin replaces OpenClaw's selected memory provider. Its automatic-memory settings are separate from Hermes. Review the [OpenClaw plugin compatibility requirements](https://github.com/vectorize-io/hindsight/blob/v0.10.2/hindsight-integrations/openclaw/README.md#openclaw-compatibility) before proceeding.

1. Open OpenClaw CLI from Launchpad and install the plugin:

   ```bash
   openclaw plugins install @vectorize-io/hindsight-openclaw
   ```

2. Run the setup wizard:

   ```bash
   npx --package @vectorize-io/hindsight-openclaw hindsight-openclaw-setup
   ```

3. Select **External API** and paste the [Hindsight API URL](#get-the-hindsight-api-url). Leave the token empty for the default Olares setup.
4. Open **Settings** > **Applications** > **OpenClaw**, click **Stop**, then **Resume** to load the plugin.
5. Start a conversation in OpenClaw and share a fact. Open Hindsight and check that it appears in the bank created for that conversation's context.

For bank selection and automatic-memory settings, see the [Hindsight plugin guide for OpenClaw](https://hindsight.vectorize.io/sdks/integrations/openclaw#configuration).

### Connect OpenCode

These steps configure `@vectorize-io/opencode-hindsight` for a project. The plugin provides memory tools and can save and recall conversations automatically.

1. Open your project folder in Files and locate `opencode.json`. For projects in OpenCode's default workspace, the path is `Home/Code/<project>/opencode.json`. Create the file in that folder if it does not exist.
2. Add the following entry to the `plugin` array, keeping existing plugins and settings. Replace the example URL with your [Hindsight API URL](#get-the-hindsight-api-url):

   ```json
   {
     "plugin": [
       [
         "@vectorize-io/opencode-hindsight",
         {
           "hindsightApiUrl": "https://your-hindsight-api-host",
           "bankId": "opencode"
         }
       ]
     ]
   }
   ```

   Use `opencode` for a separate bank, or enter an existing bank ID to share its memories.

3. Save the file. Open OpenCode Terminal from Launchpad, change to the project directory, and run `opencode`. The plugin installs automatically on startup.
4. Ask OpenCode to save a fact with `hindsight_retain`, then retrieve it in a new session with `hindsight_recall`. Check the results in the selected Hindsight bank.

See the [Hindsight plugin guide for OpenCode](https://hindsight.vectorize.io/sdks/integrations/opencode) for additional settings and its successor, the Coding Agents plugin.

## FAQs

### Why does Hindsight report that an LLM API key is required?

Hindsight received an empty model API key.

1. Open **Settings** > **Applications** > **Hindsight** > **Manage environment variables**.
2. Set `HINDSIGHT_API_LLM_API_KEY` to `not-required` for Router. For a model service that requires authentication, enter its valid key.
3. Click **Confirm**, then **Apply**.

### Why does the API health check show a login prompt?

Check the Hindsight API entrance's [authentication level](../manual/olares/settings/manage-entrance.md#set-the-authentication-level-and-mode) and confirm it is set to **Internal**. Run the check from the Hermes terminal as described in [Get the Hindsight API URL](#get-the-hindsight-api-url). When accessing the entrance from your computer, enable LarePass VPN.

### Why does Hindsight fail to start with `upstream_circuit_open`?

Router has stopped forwarding requests after repeated failures from a model service. Check the model set in `HINDSIGHT_API_EMBEDDINGS_MODEL`. Send it a short input and inspect its logs in [Control Hub](../manual/olares/controlhub/manage-container.md).

If the logs show `infer failed on device GPU.0: general error`, fix the embedding model's inference problem before retrying Hindsight. Increasing Hindsight's resources does not resolve an error in a separate model service.

### Why can't Hermes recall a newly saved fact?

Check that the fact appears in the bank and both conversations [use the same bank ID](#choose-the-bank-hermes-uses). The Hindsight plugin can limit searches to `observation`, which contains summaries of stored facts. New facts might not appear until Hindsight finishes creating those summaries.

To include raw facts, set `recall_types` to `"observation,world,experience"` in the provider configuration, then start a new session. This setting affects both automatic recall and the manual recall tool.

### Why are memory operations slow?

Hindsight extracts facts, creates embeddings, and processes memories in the background. These tasks can continue after Hermes replies. Check the bank and tool result before submitting the same content again.

Memory processing also shares model capacity with chat requests. Try saving a short fact and check the Hindsight and model logs. [Turn off automatic memory](#turn-off-automatic-memory) to save memories only when you ask. Check resource usage before increasing the app's CPU or memory allocation.

## Learn more

- [Hermes Agent](hermes.md): Set up the agent and its model connection.
- [Olares Router](olares-router.md): Configure model routes and understand authentication.
- [Hindsight documentation](https://hindsight.vectorize.io/): Explore memory banks, integrations, and API features.
