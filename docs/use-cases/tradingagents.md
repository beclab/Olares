---
connectionVersion: "1.12.7"
connectionLatestPath: /use-cases/tradingagents
outline: [2, 3]
description: Connect TradingAgents to local Glimmer 1.5 NVFP4 (Basalt) through Olares Router, compare historical prices and export a PDF report or a Markdown transcript.
head:
  - - meta
    - name: keywords
      content: Olares, TradingAgents, AI trading, multi-agent, local LLM, Glimmer 1.5, Basalt, market analysis, financial research
app_version: "1.0.14"
doc_version: "3.0"
doc_updated: "2026-12-31"
---

# Analyze financial markets with TradingAgents

<VersionRouteSelect />

TradingAgents brings AI agents and financial data tools into the web terminal. Ask a question in plain language, review the sources behind the answer and continue the research in the same session.

:::warning Disclaimer
TradingAgents is an open-source AI trading and market analysis aid. It does not provide certified financial investment advice or any guarantee of returns.

Olares provides the platform to run TradingAgents but does not operate, endorse, or control the TradingAgents software or any trading activities conducted through it. Olares assumes no responsibility for the software's analysis outcomes.

Financial markets carry high risk, and market volatility can lead to partial or total loss of funds. The strategies, parameters, and examples in this guide are for technical demonstration only and do not represent trading advice. Ensure you fully understand the risks before trading, and bear the full consequences of your trading decisions based on these AI-generated reports.

The TradingAgents project developers, contributors, and Olares are not responsible for any direct or indirect losses resulting from the use of this project.
:::

## Before you begin

This guide uses TradingAgents 1.0.4 from Olares app package 1.0.14. You'll compare two securities using historical prices and export the result as a PDF.

This example runs Glimmer 1.5 NVFP4 on your device through the `default-chat` route in [Olares Router](./olares-router.md). Inference runs locally. TradingAgents still needs internet access to retrieve historical prices from Yahoo.

| Model type | Model | How to get it |
| :--- | :--- | :--- |
| Chat | [Glimmer 1.5 NVFP4 (Basalt)](https://www.olares.com/market/app/market.olares/basaltmuseglimmer15nvfp4) | Install from Market |

1. Check the [Basalt hardware requirements](./llm-base-apps.md#basalt). You need an NVIDIA Blackwell GPU with 24 GB of VRAM and driver R580 or later. In exclusive GPU mode, pause any other model using the GPU first.
2. In Market, search for and install **Glimmer 1.5 NVFP4 (Basalt)**. Open its model console from Launchpad. Wait for the model download to finish and **Engine** to show **Running**.

## Install TradingAgents

1. Open Market and search for **TradingAgents**.
2. Click **Get**, then **Install**. You can install the app without entering a model name or API key.

:::warning Upgrading from an earlier version
Before upgrading, keep a secure copy of any connection details saved only in the installation form or `Data/tradingagents/.env`. Your reports and settings saved in the app are preserved. The launcher ignores the old file and model settings or keys set with `export`.

Re-enter missing settings during setup or use `/model` and `/login`. After verifying the new configuration, you can delete the old `.env` file, which may contain plaintext keys. If you added skills under `~/.agents/skills` in an older container, back them up before upgrading and restore them afterward.
:::

## Connect to Glimmer through Router {#connect-a-local-model}

### Check the model and address

1. Open **Router** from Launchpad and find `default-chat` under **Default models**. Note its current setting. Changing this route affects other apps that use it.
2. If the route points elsewhere, click **Edit route**. Under **Target model**, select the local `jesdga/Muse-Glimmer-1.5-Basalt:NVFP4` and click **Save**. Verify that the route points to this model and shows **Callable**.
3. <!--@include: ../reusables/ai-service-connections.md#router-openai-base-url-->

### Configure TradingAgents

1. Open **TradingAgents** from Launchpad. The interactive CLI starts automatically. If you already see the chat prompt, enter `/model`.
2. Under **Where should answers come from?**, select **OpenAI-compatible server**.
3. Enter each value and press **Enter**.

   | Prompt | What to enter |
   | --- | --- |
   | Server address | The Router URL ending in `/v1` |
   | Model | `default-chat` |
   | Server API key | Press **Enter** to skip. Olares supplies the identity of the app running on your device. |
   | Tauric API key, if prompted | Press **Enter** to skip for this example. To add it later, enter `/login` and select **Tauric**. |

4. Enter `/status`. Check that the model is `default-chat (openai-compatible)`. With no Tauric key, **Yahoo prices only** is sufficient for this example. If the context shows **32.8k** and the CLI warns that the window is unknown, [check the context window](#context-window) before continuing.

:::tip Other ways to connect
To connect directly to a provider such as DeepSeek, enter `/model`, select the provider and follow the prompts. For a direct Ollama or Muse connection, choose **OpenAI-compatible server** and supply that server's URL, exact model ID and key if required. Use `/login` to update provider credentials.
:::

## Run a market analysis

Enter the following question at the chat prompt and press **Enter**.

```text
Use historical price data to compare AAPL and SPY from January 5 to January 30, 2026. Show the dates, closing prices and percentage changes in a table. Cite the data source. If data is unavailable, say so and do not invent prices.
```

Watch for `price_history` calls for both symbols. Check the dates and data sources in the response. For example, the price series may use closes adjusted for splits and dividends. Check whether each percentage is a daily change or a change over the full period.

To refine the result, ask a follow-up question in the same session. For example, ask which security had the larger percentage change over the full period. Use `/new` to start a separate session or `/resume` to return to an earlier one.

## Export and find the report {#review-analysis-reports}

1. With the answer you want to save still the latest response, enter `/export`.
2. Under **Export what?**, select **PDF report** for the latest answer. **Markdown** saves the entire conversation. **Both** creates two files.
3. At **Save to**, press **Enter** to accept the suggested path. In a newly opened web terminal, the default is `/app/data/reports/tradingagents-<session-id>.pdf`.
4. Wait for the save confirmation. In Files, open **Data** > **tradingagents** > **reports** and open the PDF. Check the question, table and sources.

To restore your previous model after the walkthrough, edit the route again and select its original target or **Automatic**.

## Troubleshooting

### The first question exceeds the context window {#context-window}

If the server does not report a window for the selected model ID, TradingAgents assumes 32,768 tokens. Even a short question can exceed that budget because the request includes tool definitions and system instructions. Starting a new session may not help.

1. Check which model serves `default-chat`. For a local model, open **Router** > **LLM** and check **Model card** for the effective context per request. For Glimmer, also check `--max-context` in the Basalt app's [ENGINE_ARGS](./llm-base-apps.md#basalt-tuning). The example uses a server limit of `262144` and a smaller client window of `131072`.
2. Enter `/exit`. In Files, back up **Data** > **tradingagents** > **tradingagents** > **config.json**.
3. In the existing `providers` > `openai-compatible` object, add or update `contextWindow`. Keep the existing `baseURL` and other fields. This example shows the relevant part of the file. Keep your own Router URL.

   ```json
   {
     "providers": {
       "openai-compatible": {
         "baseURL": "https://router.laresprime.olares.com/v1",
         "contextWindow": 131072
       }
     }
   }
   ```

   Use `131072` only if the backend supports at least 128K tokens per request. This setting tells the client how much context to use. It does not increase the server's capacity. Check it again if you switch servers or the model behind `default-chat` changes.
4. Save the file. At the Bash prompt, run `tradingagents` and enter `/status` in the CLI. For the example above, the context should read **131k tokens**. Retry the question.

### The terminal shows Process exited

Click **Restart bash** or open a new terminal tab. If you see a Bash prompt, run `tradingagents`. Use `/resume` to reopen an earlier session.
