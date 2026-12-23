---
outline: [2, 3]
description: Crawl4AI can extract text from a web page in its Playground. Basic Markdown extraction works without Ollama or a model API key.
head:
  - - meta
    - name: keywords
      content: "Olares, Crawl4AI, Playground, Markdown, web pages"
app_version: "1.0.9"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

# Extract Markdown with Crawl4AI

Crawl4AI can extract text from a web page in its Playground. Basic Markdown extraction works without Ollama or a model API key.

## Open the Playground

1. Install **Crawl4AI** from Market on Olares 1.12.6 or later. Open Crawl4AI from Launchpad.
2. Open **Playground**. If the landing page shows the API instead, open `/playground` on the same domain.

## Check the extracted text

1. Enter `https://example.com/` as the page URL. Leave the browser and crawler settings at their defaults and run the crawl.
2. Open the Markdown result and look for `Example Domain`. If the request fails, check whether Olares can reach the page.

The packaged Playground uses the Olares entrance for access control. Keep the [entrance restricted](../manual/olares/settings/manage-entrance.md) because Crawl4AI 0.8.9 on Olares has API token checks disabled.

## Learn more

- [Configure a crawl in the Crawl4AI Playground](https://docs.crawl4ai.com/core/self-hosting/#playground-interface)
