---
outline: [2, 3]
title: Enable web search in OpenClaw
description: Connect OpenClaw to SearXNG on Olares to search the web for current information and check the sources in chat.
head:
  - - meta
    - name: keywords
      content: Olares, OpenClaw, SearXNG, web search, web_search, web_fetch
app_version: "3.0.5"
doc_version: "1.0"
doc_updated: "2026-12-31"
---

# Enable web search in OpenClaw

Web search lets OpenClaw look up current information and include links to its sources in chat. This guide uses SearXNG, a search service you can run on Olares without an API key.

## Learning objectives

- Connect OpenClaw to SearXNG for web search.
- Verify that OpenClaw searches the web and check its sources.

## Prerequisites

- Olares 1.12.8 or later.
- [OpenClaw](openclaw.md#install-openclaw) installed and ready for [browser chat](openclaw.md#chat-with-openclaw) with a model that supports tool calls.

## Get the SearXNG endpoint

OpenClaw needs the address of the SearXNG service on your Olares device. If SearXNG is already installed, skip the first step.

1. As an administrator, open Market, search for "SearXNG", click **Get**, then **Install**, and wait for the installation to finish.
2. In Olares Settings, go to **Applications** > **SearXNG** > **Entrances** > **SearXNG** and copy the HTTPS URL under **Endpoint**.

## Connect OpenClaw to SearXNG

Use the OpenClaw configuration wizard to select SearXNG as your search provider and enter the address you copied.

1. Open **OpenClaw CLI (SSH)** from Launchpad.
2. Run the following command to configure web tools.

   ```bash
   openclaw configure --section web
   ```

3. Follow the prompts to set up web search. Press **Enter** to confirm each choice.

   | Prompt | What to do |
   | :--- | :--- |
   | **Enable the web_search tool?** | Select **Yes**. |
   | **Search provider** | Type `searx` to find **SearXNG Search**, then select it. |
   | **SearXNG Base URL** | Paste the endpoint URL you copied. |
   | **Install SearXNG plugin?** | Select **Download from npm (@openclaw/searxng-plugin)** and wait for **Installed SearXNG plugin**. |
   | **Enable the web_fetch tool?** | Select **Yes** to let OpenClaw read individual web pages. |

## Verify web search

OpenClaw can retrieve a page directly without using SearXNG. To verify the connection, check which tool OpenClaw used to find the answer.

1. Open **OpenClaw** from Launchpad and click **New session**.
2. Ask OpenClaw to search the web and include a link to the source. Here's an example.

   ```text
   Search the web for the latest stable release of Firefox for desktop.
   What's the version number, and when was it released?
   Include a link to Mozilla's release notes.
   ```

3. Check that OpenClaw used `web_search` in the chat, then open the link to verify the version number and release date.
