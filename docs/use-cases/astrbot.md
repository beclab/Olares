---
outline: [2, 3]
description: Use AstrBot's web chat to try a model before connecting a messaging platform.
head:
  - - meta
    - name: keywords
      content: "Olares, AstrBot, model provider, WebUI"
app_version: "1.0.11"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

# Connect AstrBot to a chat model

Use AstrBot's web chat to try a model before connecting a messaging platform.

## Sign in to the dashboard

1. Install AstrBot from Market on Olares 1.12.6 or later. Choose an initial password with at least eight characters, including uppercase and lowercase letters and a digit. Leave password reset off for a new installation.
2. Open AstrBot from Launchpad. Sign in as `astrbot` with the password you set and change it in the dashboard.

## Choose the chat model

1. Open **Providers** > **Chat Completion** and add a provider. For an OpenAI-compatible service, enter a provider name, the API base URL, and the key from that service.
2. Fetch the available models, enable a chat model, and test it. If the provider cannot list models, enter its model ID manually.
3. Open the active configuration, select that model for chat, and save. Start a web chat and send a question.

## Learn more

- [Set up AstrBot model providers](https://docs.astrbot.app/en/providers/start.html)
