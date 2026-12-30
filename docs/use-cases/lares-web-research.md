---
outline: [2, 3]
description: Connect a web research provider to Lares, search public sources, review the returned links, and synthesize findings in a conversation.
head:
  - - meta
    - name: keywords
      content: Olares, Lares, web research, SearXNG, Firecrawl, Tavily, web search, local AI
app_version: "0.28.0"
doc_version: "1.1"
doc_updated: "2026-12-30"
---

# Research the web with Lares

In Lares 0.28.0 or later, you can choose how to search the web and how to read pages independently. Use a search provider to find links. To read a URL you already have, Lares can fetch the page directly or use Router.

This guide connects SearXNG as a search provider, checks the connection with a small source-finding task, and then uses the results in a larger research request.

## Learning objectives

In this guide, you will learn how to:

- Choose between search and scrape providers.
- Configure a web research provider in Router.
- Select a search service in Lares and inspect its sources.

## Prerequisites

- [Lares prepared with a tool-capable chat model](lares.md).
- One web research provider. This guide uses SearXNG installed from Market.

## Choose a web research provider

Router labels providers by the capability they supply.

| Capability | Providers | What Lares can do |
|:---|:---|:---|
| `search` | SearXNG, Serper, Tavily | Find pages and return titles, snippets, and links. |
| `scrape` | Firecrawl, Crawl4AI, Tavily, Jina Reader | Read a provided URL for analysis, summarization, or saving. |

SearXNG, Firecrawl, and Crawl4AI run as apps on Olares. Install the app from Market, then copy its endpoint from Olares **Settings** > **Applications** > **[App name]** > **Entrances**. Serper, Tavily, and Jina Reader require credentials from their providers.

## Connect SearXNG in Router

1. Open Olares **Settings** > **Applications** > **SearXNG** > **Entrances**.
2. Select the SearXNG entrance and copy its **Endpoint** URL.
3. Open Router and go to **Tools** > **Manage providers**.
4. Select **SearXNG** and enter:

   - **Provider name:** `localsearxng`
   - **SearXNG instance URL:** The endpoint copied in step 2

5. Click **Add**. The provider appears under **Available**.
6. Click <i class="material-symbols-outlined">add</i> to enable it.

   ![Enable SearXNG in Router](/images/manual/use-cases/router-search-tool-enable.png#bordered)

   The provider appears under **Configured**.

   ![SearXNG enabled in Router](/images/manual/use-cases/router-search-tool-enabled.png#bordered)

## Select the search service in Lares

1. Open Lares and go to **Settings** > **Web Search**.
2. Click **Refresh**.
3. Select `localsearxng` from **Default search service**.

## Choose how to read a page

In Lares settings, choose how to fetch webpages. This setting is independent of **Default search service**.

- To read a public URL directly, choose direct access. You can use this option without a Router page reader.
- To use a service such as Firecrawl, [configure and test the page reader in Router](olares-router.md#test-page-reader), then select Router in Lares.

To check page reading, paste a public URL into a conversation and ask Lares to summarize a specific section. Compare the summary with the original page.

## Check the connection

Start with a small request so you can inspect each returned link:

```text
Use web search to find three relevant public sources about preserving a
personal voice when using AI writing tools. For each source, return the
title, URL, and a one-sentence summary.
```

Open the links and check that the pages match the summaries. If no links appear, confirm that SearXNG works directly, then refresh the provider list in Lares.

## Run a larger research task

Once the source check succeeds, ask Lares to search, read, and synthesize material. State the question, source requirements, and desired output. For example:

```text
Research practical methods for preserving an author's voice when using AI
editing tools. Use at least five public sources, including two first-party
sources from writing or publishing organizations. Compare the methods,
identify tradeoffs, and produce a concise report with inline source links.
```

Review the cited pages before relying on the report. A successful search connection confirms that Lares can retrieve results, but it does not establish that every generated claim is supported by its source.

## Learn more

- [Get started with Lares](lares.md): Prepare the model and run a first read-only task.
- [Set up SearXNG](searxng.md): Install and use the search service directly.
- [Use Firecrawl](firecrawl.md): Prepare a page-reading service for website content.
