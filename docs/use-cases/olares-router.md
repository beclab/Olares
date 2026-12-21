---
outline: [2, 3]
title: Use Olares Router as your AI gateway
description: Connect AI apps to local and cloud models through Olares Router. Choose a model name and get the right URL and credentials for your app.
head:
  - - meta
    - name: keywords
      content: Olares, Router, AI gateway, OpenAI-compatible API, model endpoint, API key, multimodal
---

# Use Olares Router as your AI gateway

Olares Router gives your apps one gateway to the local models and cloud services connected to Olares. Configure a provider in Router, then use its models from compatible apps without entering the provider's credentials in each app. Router is available on Olares v1.12.7 and later.

This guide covers preparing a model, choosing its name, and getting connection details for apps running in Olares or on your computer.

## Prepare a model

Open Router from Launchpad. You need an administrator account to manage providers and configure models.

If a model is already available for the capability you need, continue to [Choose a model name](#choose-a-model-name). Otherwise, prepare a local model or connect a cloud provider:

### Use a local model

1. Install a model app from Market. For a custom LLM, follow [Run local LLMs with an Engine Base app](llm-base-apps.md).
2. Open the model's Model Console and wait for **Model** to show **Ready** and **Engine** to show **Running**. Router discovers models from installed model apps.

### Use a cloud model

1. On the relevant capability page, such as **LLM**, click **Manage providers** and select the provider.
2. Enter its required credentials and connection settings, then save the provider.
3. Add the models you want to use from that provider.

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

## Choose a model name

Use a default system name when you want an app to follow Router's default selection. Use the full model name when you want that app to keep using a specific model.

### Choose a default system name

1. Open **Default models** and find the capability your app needs.
2. Check the selected model or service. To use a different one, change the selection for that capability.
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

The [naming reference](#understand-model-naming-conventions) explains provider prefixes, aliases, and model groups.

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

3. On **API keys**, create a Router API key for the client.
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

## What is Olares Router

Router sits between callers and the models or services that perform their requests. It handles authentication, access control, quotas, and routing, and records usage by caller.

![Olares Router architecture](/images/manual/use-cases/router-archi2.png#bordered)

- Callers include apps in Olares, requests carrying an Olares user's platform identity, and external clients using Router API keys.
- Router selects the backend from the requested model name or route. Cloud provider credentials stay in Router rather than being distributed to each client.
- Backends perform the work. Local LLM and audio engines are managed through Model Console, FlowStudio runs its workflows, and installed tool apps provide services such as search. Cloud models run at their external providers.

### How callers authenticate with Router

| Request source | How Router identifies the caller | What the caller supplies |
| --- | --- | --- |
| App running inside Olares | The platform supplies the app identity | No Router API key |
| Request carrying an authenticated Olares user's platform identity | The platform supplies the user identity | No Router API key |
| Independent client on your computer or another external device | Router validates the API key and attributes usage to its owner | A Router-issued API key, sent as `Authorization: Bearer <api-key>` |

Deleting a Router API key ends access through that key.

## Understand model naming conventions

### Names with a slash

Router splits a qualified model name at the first slash. The part before it identifies the provider. Everything after it is the model name, including any additional slashes or suffixes.

| Example | Provider | Model name |
| --- | --- | --- |
| `deepseek/deepseek-v4-flash` | `deepseek` | `deepseek-v4-flash` |
| `Olares/unsloth/Qwen3.5-27B-GGUF:Q4_K_M` | `Olares`, for a local workload | `unsloth/Qwen3.5-27B-GGUF:Q4_K_M` |

These are naming examples. Copy your model's complete name from Router rather than reconstructing it from a Market title or a Hugging Face repository path.

### Names without a slash

Names without a slash refer to routes configured in Router:

| Route | Purpose |
| --- | --- |
| System default | A system-defined name such as `default-chat` or `default-tts` that resolves to the model selected for that capability |
| Model group | One name for a group of models used for load balancing |
| Alias | A custom short name for a model |

A group or alias must exist in Router before an app can use it. For ordinary app setup, use a system default or copy the full model name.
