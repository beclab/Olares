---
outline: [2, 3]
description: SillyTavern needs a model service to generate replies. Use the default chat model in Olares Router or connect directly to a provider.
head:
  - - meta
    - name: keywords
      content: "Olares, SillyTavern, Chat Completion, OpenAI-compatible API"
app_version: "1.0.13"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

# Connect SillyTavern to a chat model

SillyTavern needs a model service to generate replies. Use the default chat model in Olares Router or connect directly to a provider.

## Get the Router address

1. Install **SillyTavern** from Market on Olares 1.12.7 or later. For a direct provider connection, skip to the next section. Otherwise, open Router from Launchpad.
2. Under **Default models**, check that `default-chat` shows **Callable**. If needed, [choose a default chat model](olares-router.md#choose-a-default-system-name).
3. <!--@include: ../reusables/ai-service-connections.md#router-openai-base-url-->

## Configure the connection

1. Open SillyTavern from Launchpad. In the API connections panel, choose **Chat Completion**.
2. For Router, set **Chat Completion Source** to **Custom (OpenAI-compatible)**. Enter the Router address ending in `/v1`, leave the API key blank, and select or enter `default-chat` as the model ID.
3. For a direct connection, choose the provider as the source instead and enter its API key and model ID.
4. Connect, open a character chat, and send a message. If Router returns a path error, check that the address contains `/v1` only once and does not end in `/chat/completions`.

## Learn more

- [Configure a custom chat completion endpoint in SillyTavern](https://docs.sillytavern.app/usage/api-connections/openai/#custom-openai-compatible-endpoint)
