---
outline: [2, 3]
description: FastGPT routes requests through model channels. Configure at least one language model and one embedding model.
head:
  - - meta
    - name: keywords
      content: "Olares, FastGPT, AI Proxy, embedding, model channels"
app_version: "1.0.19"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

# Add models to FastGPT

FastGPT routes requests through model channels. Configure at least one language model and one embedding model.

## Sign in and check the model list

1. Install FastGPT from Market on Olares 1.12.6 or later. Set the initial password for `root` when prompted.
2. Open FastGPT from Launchpad. Sign in as `root` and open **Admin** > **System Resources** > **System Models**.
3. Find a language model and an embedding model supported by your provider. If either is missing, add its name, type, and exact provider model ID to the model configuration.

## Connect a channel

1. Add a model channel, choose the provider, and enter its API key. For a custom endpoint, enter the provider's base URL. Select the models this key can access.
2. Save and test the channel. If the two models use different services, add a channel for each service.
3. Create a chat application, choose the language model, and send a question in the preview.

## Learn more

- [Configure models and channels in self-hosted FastGPT](https://doc.fastgpt.io/self-host/config/model/intro)
- [Build a chat agent](https://doc.fastgpt.io/guide/build/chat-agent)
