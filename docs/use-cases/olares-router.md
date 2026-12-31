---
outline: [2, 3]
title: Use Olares Router as your AI gateway
description: Manage AI models in Olares Router, create API keys, connect apps, and adjust local model context, engine arguments, and reasoning effort.
head:
  - - meta
    - name: keywords
      content: Olares, Router, AI gateway, OpenAI-compatible API, model endpoint, API key, multimodal
---

# Use Olares Router as your AI gateway

Olares Router gives your apps one gateway to the local models and cloud services connected to Olares. Configure a provider in Router, then use its models from compatible apps without entering the provider's credentials in each app. Router is available on Olares v1.12.7 and later.

Use Router to select default models, connect apps, create API keys, and adjust a local model’s startup arguments and reasoning settings.

## Prepare a model

Open Router from Launchpad. You need an administrator account to manage providers and configure models.

If a model is already available for the capability you need, continue to [Choose a model name](#choose-a-model-name). Otherwise, prepare a local model or connect a cloud provider:

### Use a local model

1. Install a model app from Market. For a custom LLM, follow [Run local LLMs with an Engine Base app](llm-base-apps.md).
2. Open the model's Model Console and wait for **Model** to show **Ready** and **Engine** to show **Running**. Router discovers models from installed model apps.

### Use a cloud model

1. On the relevant capability page, such as **LLM**, click **Manage providers** and select the provider.
2. Enter a **Provider name** and the credentials and connection settings required by that provider, then click **Add**.
3. In the provider’s model list, find a model under **Available** and click **Add this model**. For a provider that discovers models from its own endpoint, use **Fetch models** instead.
4. Return to the capability page and check that the models you added appear.

The provider's API key belongs in Router. Apps connecting to Router use the credentials described [below](#get-connection-details-from-router).

### Find the capability you need

Router organizes models and services into four capability pages:

| Page | Capabilities | Examples |
| --- | --- | --- |
| **LLM** | Chat and responses | Local Qwen models and models from providers such as OpenAI, Anthropic, DeepSeek, and Google Gemini |
| **Audio** | Speech and audio processing | Speech-to-text, text-to-speech, voice activity detection, speaker diarization, alignment, audio enhancement, and voice changing |
| **Creative** | Image, video, music, and 3D generation | Text-to-image, text-to-video, music generation, and 3D generation |
| **Tools** | Supporting services for AI apps | Embeddings, web search, page reading, reranking, OCR, and translation |

A shared gateway does not make every capability available through the same request format. Your app must support the Router API for the capability it uses. For example, a chat connection alone does not configure web search or speech synthesis.

### Test a page reader {#test-page-reader}

A search service finds links. A page reader retrieves the content at a specific URL. To check that Router can read a page before you connect an app, use the URL test in Router 2.8.0 or later.

1. Open **Tools** > **Manage providers** and select Firecrawl, Crawl4AI, or Jina.
2. For a local service, copy its endpoint from **Settings** > **Applications** > **[App name]** > **Entrances** in Olares. Enter the endpoint and any credentials required by the provider.
3. In the URL test, enter a public page you want to read, such as `https://example.com/`. Run the test and check the response time and extracted character count. If the count is zero or the test fails, check the error details and try another public page to rule out a problem with the site.
4. Enable the provider. If your app uses `default-scrape`, check that this route is **Callable** under **Default models**.

## Choose a model name

Use a default system name when you want an app to follow Router's default selection. Use the full model name when you want that app to keep using a specific model.

### Choose a default system name

1. Open **Default models** and find the capability your app needs.
2. Check the selected model or service. To change it, click **Edit route** on that row, choose a **Target model**, and click **Save**. Keep **Automatic** if you want Router to choose an available compatible model.
3. Wait until the row shows **Callable**, then use its system name in your app.

Common system names include:

| Capability | Name |
| --- | --- |
| Chat | `default-chat` |
| Embeddings | `default-embedding` |
| Reranking | `default-rerank` |
| Web search | `default-search` |
| Page reading | `default-scrape` |
| Text to speech | `default-tts` |
| Speech to text | `default-stt` |

Changing a default affects apps that use that name. Apps configured with a full model name keep using that model. After changing the default embedding model, reindex existing content in knowledge bases that use it.

`default-search` is a Router route name. Use it only with an app that calls Router's search API. The SearXNG settings in Open WebUI and Vane still take a SearXNG entrance URL.

### Use a specific model

1. Open the capability page for your model, such as **LLM** for chat or **Tools** for embeddings.
2. Find the model and click **View connection example**.
3. In **How to call this model**, copy the complete model name, including the provider prefix. Use that name in your app's model field.

For example, `Olares/unsloth/Qwen3.5-27B-GGUF:Q4_K_M` is a complete model name. Copy your own model’s name from Router rather than entering its Market display name or a Hugging Face repository path.

## Create an API key

Create a Router API key for a client running on your computer or another external device. Apps running inside Olares use their platform identity and do not need one.

1. Open **API keys** and click **Create a key**.
2. Fill in the key settings:

   | Field | What to enter |
   | --- | --- |
   | **Key name** | A name that identifies the client, such as `OpenCode on my laptop` |
   | **Owner** | Keep your own account selected for your client |
   | **Available models** | Keep **All models**, or select the models or routes the client needs. Include `default-chat` if the client uses that route |
   | **Expiration** | Choose an expiry period, or **Never** if the key should not expire |
   | **Quota limits (optional)** | Set usage limits if needed, or leave them unset |

3. Click **Create**.
4. In **API key created**, click **Copy** and save the full key before closing the window. Router shows it only once.
5. Paste this key into your client’s API key field when [configuring its connection](#connect-an-app-running-on-your-computer).

To change the key’s name, model access, or expiry later, use **Edit** in its row. Use **Revoke** to stop access through that key. Clients using it will need a new key to connect again.

## Get connection details from Router

Choose the steps for where your app runs. An app installed in Olares and a client running on your computer can use the same model, but their addresses and authentication requirements differ.

### Connect an app running in Olares

If the app already supplies a working Router connection, keep it. For an app that requires manual configuration:

1. Open Router. <!--@include: ../reusables/ai-service-connections.md#router-openai-base-url-->

   This is the Base URL for OpenAI-compatible apps. For Anthropic-compatible apps such as Claude Code, use your Router domain without `/v1`. These apps add `/v1/messages` themselves:

   ```text
   https://router.laresprime.olares.com
   ```

2. In the app's model field, enter the name you chose above, such as `default-chat` or the full model name.
3. Leave the API key empty. If the app requires a value, enter `olares`. Olares supplies the app's identity to Router.
4. Save the connection in your app and [check that it works](#check-the-connection).

### Connect an app running on your computer

1. In Router, find your model on its capability page and click **View connection example**.
2. In **How to call this model**, choose the connection for your network:

   | Connection | What to use |
   | --- | --- |
   | **Devices in LAN** | Keep your computer on the same local network as Olares. Copy the Base URL shown for your operating system. |
   | **Remote** | Enable [LarePass VPN](../manual/larepass/private-network.md#enable-vpn-on-larepass) on your computer, then copy the remote Base URL. |

3. [Create a Router API key](#create-an-api-key) for the client, or use an existing key that allows the selected model or route.
4. In the client, enter the copied Base URL, the model name you chose above, and the Router API key. Use the URL format required by the client. OpenAI-compatible clients use the `/v1` Base URL. Claude Code uses the Router address without `/v1`.
5. Save the connection and [check that it works](#check-the-connection).

Both LAN and remote clients need a Router API key. Signing in to Olares in your browser or connecting LarePass VPN does not supply that identity to a separate client. The placeholder `olares` used by apps inside Olares does not work as an external client's API key.

For a complete client setup example, see [Connect OpenCode CLI on your computer](opencode.md#run-opencode-from-your-computer).

## Check the connection

For a chat model, select the configured connection in your app and send a short message. Then open Router's **Usage** page and find the request by its time and caller. Check that the model is the one you intended to use and that **Status** shows **Success**.

For other capabilities, run the corresponding action in your app, such as generating speech or embedding a document, and check its request in **Usage**.

If the request fails:

- Check that the selected model is available. For a local model that has not finished starting, see [Model or engine is not ready](../manual/help/ts-model-engine-not-ready.md).
- Check that the Base URL matches the client's API format and connection location.
- For a client on your computer, check its Router API key and network connection. If a LAN hostname does not resolve, see [Access Olares over your local network](../manual/get-started/local-access.md).


## Configure a local model

Open a local model’s **Model card** in Router to change its engine arguments, declared capabilities, and sampling parameters. These settings apply to that model wherever it is used. Changing `default-chat` only selects a model; it does not change that model’s configuration.

The model app must be running before you can edit its card. If Router shows **App is paused**, resume the app from **Market** > **My Olares** and wait for Model Console to show **Model: Ready** and **Engine: Running**.

### Check the context length

<!--@include: ../reusables/ai-service-connections.md#model-context-window-->

### Change engine startup arguments

Changing **Engine args** restarts the inference engine and temporarily interrupts access to the model. Finish active requests before saving.

1. On **LLM**, find the local model and click its information icon to open **Model card**.
2. Click **Edit**. In **Engine args**, change the relevant existing option while keeping the other arguments. For example:

   | What to change | Engine | Example |
   | --- | --- | --- |
   | Context length | llama.cpp | Replace the existing `-c` value with `-c 65536` for a 65,536-token context budget |
   | Concurrent requests | llama.cpp | Replace the existing `-np` value with `-np 1` to process one request at a time |
   | GPU memory fraction | vLLM | Set `--gpu-memory-utilization 0.9` to use up to 90% of the GPU memory visible to the engine |

   These are examples, not settings to copy into every model. Larger contexts and more concurrent requests need more memory. See the [engine parameter reference](llm-base-apps.md#engine-tuning-arguments) for your engine’s options.

3. Click **Save**. Open the model’s Model Console and wait for **Engine** to return to **Running**. If Router reports that an application restart is required, restart the model app as instructed by the message.
4. Reopen **Model card** to check the saved arguments and context. After changing context length, update your client’s context setting to the model’s per-request limit or lower, then send a short request.

To restart the inference engine without changing its arguments, use **Restart engine** in **Model card** and wait for it to return to **Running**.

The minimum GPU memory reserved for an instance is configured separately in [the model app’s environment settings](llm-base-apps.md#adjust-the-instance-s-gpu-memory-requirement). For Basalt’s context and KV cache settings, follow [the Basalt environment steps](llm-base-apps.md#change-context-length-or-gpu-memory-usage).

### Configure thinking effort

For a model that supports selectable reasoning levels, configure `reasoning_effort` in its model card so compatible clients can offer those choices. The available values depend on the model and engine. Declaring a capability does not add it to a model that does not support it.

1. Open the model’s **Model card** and click **Edit**.
2. Under **Capabilities**, enable **reasoning_effort**.
3. Under **Sampling parameters**, find `reasoning_effort`. Edit its existing row, or click **Add parameter** if it is missing.
4. Set its type, default, and supported options. For example, Glimmer 1.5 NVFP4 (Basalt) uses:

   | Field | Example value |
   | --- | --- |
   | **Name** | `reasoning_effort` |
   | **Type** | `string` |
   | **Default** | `low` |
   | **Min** / **Max** | Leave blank |
   | **Options** | `low,medium,high,xhigh` |

   To change the default to `medium`, update **Default** while keeping `medium` in **Options**. Use the values supported by your model rather than applying this example to every model.

5. Click **Save**. Reopen the card and check `reasoning_effort` under **Tunable parameters**.
6. In Lares, start a new conversation, select the model, and choose a level such as **Low** from the reasoning menu beside the model selector. In other clients, use their reasoning setting or the API request’s `reasoning_effort` field.

To check what Lares sends, submit a short message, open **Trajectory**, select the request, and find **Options**. A Low selection appears as `"reasoningEffort": "low"`. This confirms the request’s setting; a client may explicitly choose a level different from the model card’s default.

The packaged [Glimmer 1.5 NVFP4 (Basalt)](https://www.olares.com/market/app/market.olares/basaltmuseglimmer15nvfp4) app uses these reasoning levels with `low` as the default.
