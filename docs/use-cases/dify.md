---
connectionVersion: "1.12.7"
connectionLatestPath: /use-cases/dify
outline: [2, 3]
description: Connect Dify to a local chat model on Olares, import a document into a knowledge base, and test a chatbot that answers questions from the file.
head:
  - - meta
    - name: keywords
      content: "Olares, Dify, chatbot, knowledge base, local model, Router"
app_version: "1.1.18"
doc_version: "2.0"
doc_updated: "2026-12-22"
---

# Build a Dify chatbot that answers questions from your documents

<VersionRouteSelect />

Dify can look up passages in a knowledge base and send them to a chat model to answer a question. In this tutorial, you'll use a one-line file to check whether your chatbot can find a workshop pickup code.

## Learning objectives

- Connect Dify to a local chat model through Olares Router.
- Create a knowledge base and test a chatbot against an uploaded file.

<!-- #region dify-workspace -->
## Install Dify and sign in

:::warning Export your data before uninstalling an older version
If you still use the Dify app from before Olares 1.12.6, follow the [migration guide](dify-upgrade.md) to export each user's app configurations and original knowledge base files before uninstalling it. The new app can't reuse the old indexes.
:::

1. Ask an Olares administrator to install [Dify](https://www.olares.com/market/app/market.olares/difyv3) from Market. As a [shared app](../manual/olares/market/shared-apps.md), Dify only needs to be installed once.
2. Open Dify from Launchpad. On first setup, follow the prompts to create the workspace owner account. For an existing workspace, ask the owner to invite you and sign in with the invited account.
<!-- #endregion dify-workspace -->

## Connect a local chat model

### Get the connection details from Router

Use a running local chat model or install one from Market that fits your device.

1. Open Router from Launchpad. Under **Default models**, check which model `default-chat` points to. If needed, ask an administrator to [select a local chat model](olares-router.md#choose-a-default-system-name). This change affects all apps that use `default-chat`. Wait for **Callable**.
2. <!--@include: ../reusables/ai-service-connections.md#router-openai-base-url-->

### Add the model in Dify

A Dify workspace owner or administrator can configure the provider. If the workspace already has a suitable local chat model, skip to creating the knowledge base.

1. Open **Integrations** > **Model Provider**. If needed, install [OpenAI-API-compatible](https://marketplace.dify.ai/plugin/langgenius/openai_api_compatible) from Dify Marketplace.
2. Under **OpenAI-API-compatible**, click **Add Model**, enter the following settings, and save.

   | Field | Value |
   | --- | --- |
   | Model type | `LLM` |
   | Model Name | `default-chat` |
   | API Base URL | The Router URL ending in `/v1` from the previous step. |
   | API Key | Leave blank. Apps in Olares use their platform identity. If the plugin requires a value, enter `olares`. |
   | Completion mode | **Chat** |
   | Model context size | Use a value within the [model's context limit](olares-router.md#check-the-context-length). |

<!-- #region dify-chatbot -->
## Import a test file

1. Create a text file named `pickup.txt` on your computer. Save this sentence in it.

   `The pickup code for the Harbor workshop is MAPLE-42.`

   To use a document from Olares Files, [download it to your computer](../manual/olares/files/add-edit-download.md#download-files) first. Dify imports a copy. If you change the original, import it again.
2. In Dify, open **Knowledge** > **Create** > **Create a ready-to-use knowledge base**.
3. Select **Import from file**, upload `pickup.txt`, and click **Next**.
4. Choose **General** for chunking and **Economical** for indexing. This indexing method uses keywords, so you don't need an embedding model.
5. Click **Save & Process**. Wait for indexing to finish and note the knowledge base name.

## Create and test the chatbot

1. Open **Studio** > **Create from Blank**. Expand **More basic app types**, select **Chatbot**, enter `Workshop FAQ`, and click **Create**.
2. In **Debug & Preview**, select the chat model you configured.
3. In the editor, click **Add** next to **Knowledge**, select your new knowledge base, and confirm.
4. In **Instructions**, enter `Answer only from the knowledge base. If the answer is missing, say "The document doesn't say."`
5. In **Debug & Preview**, ask `What is the pickup code for the Harbor workshop?` Check that the answer includes `MAPLE-42`.

If the code is missing, [test retrieval](https://docs.dify.ai/en/self-host/use-dify/knowledge/test-retrieval) in the knowledge base with the same question. If the test returns the code, check that the chatbot uses the correct knowledge base. Once the chatbot answers correctly, you can click **Publish**.

## Learn more

- [Configure model providers in Dify](https://docs.dify.ai/en/self-host/use-dify/workspace/model-providers)
- [Choose a knowledge base indexing method](https://docs.dify.ai/en/self-host/use-dify/knowledge/create-knowledge/setting-indexing-methods)
- [Configure a chatbot in Dify](https://docs.dify.ai/en/self-host/use-dify/build/chatbot)
<!-- #endregion dify-chatbot -->
