---
outline: [2, 3]
description: BISHENG uses the model services you configure in its settings. The Olares package no longer requires Ollama, so check your provider settings after an upgrade.
head:
  - - meta
    - name: keywords
      content: "Olares, BISHENG, LLM provider, model management"
app_version: "1.0.16"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

# Add a model provider in BISHENG

BISHENG uses the model services you configure in its settings. The Olares package no longer requires Ollama, so check your provider settings after an upgrade.

## Open model management

1. Install **BISHENG** from Market on Olares 1.12.6 or later. Open the app from Launchpad.
2. On a new installation, register the first account to become the system administrator. For an existing installation, sign in as an administrator.
3. Open model management in BISHENG settings. Check whether the provider you want to use is already listed before adding it.

## Configure and test a chat model

1. Add or edit a provider. For a cloud service such as OpenAI, enter a name for the connection and the provider's API key. For an existing Ollama service, select **Ollama** and enter its server address as reachable from BISHENG.
2. Add a language model using the model ID from that service. Save the configuration and check that the model appears in the provider's list.
3. Select the model in a BISHENG assistant and send a short question in its preview. If the service runs in a separate app, check that the address points to that service. `localhost` refers to BISHENG's own environment.

## Learn more

- [Review BISHENG 2.4 setup and administrator registration](https://github.com/dataelement/bisheng/tree/v2.4.0#quick-start)
