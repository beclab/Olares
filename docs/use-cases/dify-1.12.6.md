---
connectionVersion: "1.12.6"
connectionLatestPath: /use-cases/dify
noindex: true
search: false
outline: [2, 3]
description: Connect Dify to a local chat model on Olares, import a document into a knowledge base, and test a chatbot that answers questions from the file.
head:
  - - meta
    - name: keywords
      content: "Olares, Dify, chatbot, knowledge base, local model, Model Console"
app_version: "1.1.18"
doc_version: "2.0"
doc_updated: "2026-12-22"
---

# Build a Dify chatbot on Olares 1.12.6

<VersionRouteSelect />

Dify can look up passages in a knowledge base and send them to a chat model to answer a question. In this tutorial, you'll use a one-line file to check whether your chatbot can find a workshop pickup code.

## Learning objectives

- Connect Dify to a local chat model using the connection details from Model Console.
- Create a knowledge base and test a chatbot against an uploaded file.

<!--@include: ./dify.md#dify-workspace-->

## Connect a local chat model

### Get the connection details from Model Console

Install a local chat model with a Model Console from Market or use one you already have.

<!--@include: ../reusables/ai-service-connections-1.12.6.md#get-model-connection-details-->

### Add the model in Dify

A Dify workspace owner or administrator can configure the provider. If the workspace already has a suitable local chat model, skip to creating the knowledge base.

1. Open **Integrations** > **Model Provider**. If needed, install [OpenAI-API-compatible](https://marketplace.dify.ai/plugin/langgenius/openai_api_compatible) from Dify Marketplace.
2. Under **OpenAI-API-compatible**, click **Add Model**, enter the following settings, and save.

   | Field | Value |
   | --- | --- |
   | Model type | `LLM` |
   | Model Name | The exact model name from Model Console. |
   | API Base URL | The exact Base URL from Model Console, with no additional path. |
   | API Key | Leave blank. |
   | Completion mode | **Chat** |
   | Model context size | Use a value within the model's context limit. |

<!--@include: ./dify.md#dify-chatbot-->
