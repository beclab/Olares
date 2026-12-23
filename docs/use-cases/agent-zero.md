---
outline: [2, 3]
description: Agent Zero uses a chat model for conversations and a utility model for background tasks such as summarization. You can use the same provider for both.
head:
  - - meta
    - name: keywords
      content: "Olares, Agent Zero, chat model, utility model, TensorZero"
app_version: "1.0.13"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

# Connect Agent Zero to a chat model

Agent Zero uses a chat model for conversations and a utility model for background tasks such as summarization. You can use the same provider for both.

## Configure a provider

1. Install **Agent Zero** from Market on Olares 1.12.6 or later. Open it from Launchpad and go to **Settings**.
2. For a hosted provider, enter its API key under **API Keys**. Under **Agent Settings** > **Chat Model**, select that provider and enter the exact model ID available to your account.
3. To use your own OpenAI-compatible endpoint instead, choose **Other OpenAI compatible** and set the model name, API base URL, and key for that endpoint. For an existing TensorZero deployment, follow the [AgentZero example](tensorzero.md#route-models-to-client-applications) for the gateway-specific names and paths.

## Check the model settings

1. Under **Utility Model**, choose a provider and model for background tasks. Save your settings.
2. Start a new chat and ask a short question. If you get `Invalid model ID`, check the model ID against the selected provider's catalog. A provider prefix can be part of the ID.

## Learn more

- [Configure the chat and utility models in Agent Zero](https://github.com/agent0ai/agent-zero/blob/v0.9.8.2/docs/setup/installation.md#chat-model-settings)
- [Get connection details from Olares Router](olares-router.md#connect-an-app-running-in-olares)
