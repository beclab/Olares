---
outline: [2, 3]
description: Set up LangBot on Olares, configure a model provider, and get a first reply from a Telegram bot without a public webhook.
head:
  - - meta
    - name: keywords
      content: "Olares, LangBot, Telegram, chat model, bot token"
app_version: "1.0.9"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

# Connect a Telegram bot to LangBot

LangBot connects a chat model to your Telegram bot. The Telegram adapter in LangBot 3.4.13 polls Telegram for messages. Olares needs outbound access to Telegram and your model provider. You can keep the LangBot management entrance internal.

## Connect a model provider

1. Install **LangBot** from Market on Olares 1.12.6 or later. Open it from Launchpad and set the administrator email and password.
2. Sign in and open **设置** (Settings). In the provider configuration, add your provider's API key and enter a model ID available to that key. For example, for an OpenAI chat model, set the OpenAI entry in `keys` and use the provider's model ID in `model`. Save the configuration.

## Connect Telegram and test a reply

1. [Create a Telegram bot with BotFather](https://core.telegram.org/bots/tutorial#obtain-your-bot-token). Copy the bot token and keep it separate from your model API key.
2. In the platform configuration, find `telegram` under `platform-adapters`. Enter the bot token in `token`, turn on `enable`, and save. Restart LangBot to apply the settings.
3. Open a private chat with your bot in Telegram, click **Start**, and send a short question.

If the bot doesn't reply, check LangBot's logs for Telegram connection errors or a rejected model request. Only one running bot instance should poll with that token.

## Learn more

- [Troubleshoot Telegram messages in LangBot](https://langbot.app/docs/en/usage/platforms/telegram/#troubleshooting)
