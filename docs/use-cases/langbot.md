---
outline: [2, 3]
description: Set up LangBot on Olares, configure a model provider, and get a first reply from a Telegram bot without a public webhook.
head:
  - - meta
    - name: keywords
      content: "Olares, LangBot, Telegram, chat model, bot token"
app_version: "1.0.15"
doc_version: "2.0"
doc_updated: "2026-12-30"
---

# Connect a Telegram bot to LangBot

LangBot 4.10.10 polls Telegram for new messages. Your Olares device needs outbound access to Telegram and the model provider. You can keep the LangBot entrance internal.

LangBot requires Olares 1.12.7 or later.

:::warning Upgrading from LangBot 3.x
Back up your data and leave room for a second copy before upgrading. The upgrade keeps your files, but you need to set up your account, bot connections, models, and pipelines again. Reinstall and configure any plugins you use.
:::

## Connect a model provider

1. Install **LangBot** from Market. Open LangBot from Launchpad, register or sign in, and select your workspace if prompted. If the setup wizard opens, click **Skip** to follow the steps below.
2. At the bottom of the LangBot sidebar, click **Models**, then **Add Provider**. Name the provider, select its type, and enter the request URL and API key from your model provider. Save the provider.
3. On the provider card, click **Add Model** and select **Chat**. For **Model Name**, enter a model ID available to your API key. Save the model.
4. Open **Pipelines** and select the default pipeline. Check that your model is the primary model. If another model is selected, choose the one you just added and save. Use **Debug Chat** to send a short question and check for a reply before connecting Telegram.

## Connect Telegram and test a reply

1. Open [BotFather](https://t.me/BotFather) in Telegram. Send `/newbot`, choose a name and a username ending in `bot`, and copy the bot token. Keep it private.
2. In LangBot, open **Bots** and create a bot. Enter a name. Under **Bind Pipeline**, select the pipeline you tested. Choose **Telegram** as the adapter.
3. Paste the BotFather token into **Token**. Click **Submit**, then check that the bot is enabled.
4. Open a private chat with the bot in Telegram, click **Start**, and send a question. Check that the bot replies in the same chat.

If **Debug Chat** works but Telegram stays silent, check the token and the bot's pipeline. Make sure only one running instance polls Telegram with that token.

## Learn more

- [Create a Telegram bot and obtain its token](https://core.telegram.org/bots/tutorial#obtain-your-bot-token)
