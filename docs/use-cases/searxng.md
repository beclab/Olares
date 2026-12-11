---
outline: [2, 3]
description: Use SearXNG on Olares to search the web, connect AI applications, and configure default search languages and engines.
head:
  - - meta
    - name: keywords
      content: Olares, SearXNG, web search, self-hosted search, Lares, Vane, Open WebUI, search language
app_version: "1.1.15"
doc_version: "2.0"
doc_updated: "2026-12-11"
---

# Use SearXNG for web search

SearXNG is a self-hosted metasearch engine that combines results from multiple search services. On Olares, you can search in its web interface or connect it to AI applications that need web sources.

## Learning objectives

In this guide, you will learn how to:

- Install SearXNG and search from its web interface.
- Configure the default search language and search engines.
- Get the SearXNG endpoint for an AI application.

## Prerequisites

- Olares 1.12.6 or later.
- An Olares administrator account to install and configure the shared application.

After installation, other members can open SearXNG from Launchpad without installing another copy.

## Install SearXNG

If you still use the legacy app installed before Olares 1.12.6, follow [Migrate SearXNG to the new architecture](searxng-migration.md) first.

1. Open Market and search for "SearXNG".
2. Click **Get**, then **Install**, and wait for installation to complete.

## Search the web

1. Open SearXNG from Launchpad.
2. Enter a search query and submit it. For example, search for `Olares documentation`.
3. Open a result to visit its source page. Use the category tabs to switch between result types.

To customize searches in your browser, open **Preferences** > **General** and choose a **Search language**. Select search engines on the **Engines** tab, then click **Save**. To change the interface language, use **User interface** > **Interface language** in Preferences.

These preferences are stored in your browser. AI applications send their own requests, so changing browser preferences does not configure those applications.

## Configure search defaults

The following settings are optional. Administrators can adjust the shared service in Olares Settings to suit the languages and search engines they need. Applying a change restarts SearXNG and briefly interrupts searches from connected applications.

### Set the default search language

Use this setting when you want searches to prefer a language and the calling application does not supply one.

1. Open Settings and go to **Applications** > **SearXNG** > **Manage environment variables**.
2. Click the edit icon beside `SEARXNG_DEFAULT_LANGUAGE`.
3. Enter `en-US` for English (United States), `zh-CN` for Chinese (China), or `all` for no language preference. The default is `all`. Leaving the value blank also uses `all`.
4. Click **Confirm**, then **Apply**, and wait for SearXNG to restart.

This setting supplies the search language when a request omits it. A language explicitly supplied by an application takes precedence. It does not change the SearXNG interface language or the language an AI model uses in its answer.

### Configure default engines and contact details

On the same **Manage environment variables** page, edit the following settings as needed. Find engine names in SearXNG under **Preferences** > **Engines**. Click **Confirm** for each edit, then **Apply** to restart SearXNG with the changes.

| Variable | How to use it |
|:---|:---|
| `SEARXNG_ENABLED_ENGINES` | Enter comma-separated engine names to enable by default, such as `bing`. Leave blank to keep the packaged defaults. Engines that require credentials or other configuration still need those settings. |
| `SEARXNG_DISABLED_ENGINES` | Enter comma-separated engine names to disable by default, such as `duckduckgo,qwant`. Leave blank to add no overrides. If an engine appears in both lists, disabling takes precedence. |
| `SEARXNG_CONTACT_URL` | Enter an administrator contact page URL or `mailto:` address suitable for publication. SearXNG displays it as a contact link and includes it in requests to Wikimedia. Wikipedia, Wikidata, and OpenStreetMap require this setting in the current package. |

Browser engine preferences can differ from these service defaults.

## Connect AI applications {#connect-ai-applications}

SearXNG supplies titles, URLs, and snippets to AI applications. The application uses a language model to generate an answer and a page-reading tool when it needs full page content.

Copy the SearXNG address, then follow the guide for the application you want to use:

1. Open Olares Settings and go to **Applications** > **SearXNG** > **Entrances**.
2. Select **SearXNG** and copy its **Endpoint** URL.

Use the HTTPS URL from **Entrances**. For manual application connections, do not copy the separate **Shared entrances** address.

| Application | Connection | Guide |
|:---|:---|:---|
| Lares | Add SearXNG as a search provider in Router, then select that service in Lares. | [Research the web with Lares](lares-web-research.md) |
| Vane (Perplexica) | Enter the endpoint in Vane's **SearXNG URL** field. Use the instance URL without `/search` or query parameters. | [Set up Vane](perplexica.md#connect-searxng) |
| Open WebUI | Select SearXNG as the web search engine and append `/search?q=<query>` to the endpoint. | [Enable web search in Open WebUI](openwebui-search.md#enable-web-search-1) |
| OpenClaw | Use the endpoint as the **SearXNG Base URL** when configuring the search plugin. | [Enable web search in OpenClaw](openclaw-web-access.md) |
| Local Deep Research | Enter the endpoint as the SearXNG URL during installation. | [Set up Local Deep Research](local-deep-research.md#prepare-the-searxng-connection) |

Lares uses SearXNG through Router in the linked workflow. The other workflows connect directly to SearXNG. Router's `default-search` route name is not a SearXNG URL.

## FAQs

### Why are there no results, or only some results?

Search engines can reject requests, require a CAPTCHA, or time out. SearXNG can still return results from engines that respond successfully.

1. Open SearXNG and repeat the query to check whether the problem also occurs outside the AI application.
2. Review any engine errors shown with the results. Check **Preferences** > **Engines** to confirm the engines you want are enabled.
3. For a CAPTCHA, rate limit, or timeout, try another available engine or retry later. For Wikipedia, Wikidata, or OpenStreetMap, ask the administrator to check `SEARXNG_CONTACT_URL`.
4. If SearXNG returns results but the AI application does not, check the application's SearXNG address and connection settings using the integration guide above.

### Why does DuckDuckGo still require a CAPTCHA after upgrading?

SearXNG `2026.12.6-8db8dcca1` fixes a default request-header issue that could trigger DuckDuckGo CAPTCHAs. DuckDuckGo can still challenge or limit requests for other reasons. Try another available engine or retry later. Changing the default search language is not a guaranteed CAPTCHA fix.

### Why is ecosyste.ms missing from the engine list?

The bundled SearXNG version includes the `ecosystems` engine for software package searches, but it is inactive by default and requires an engine-specific `contact_email` setting. The current Olares package does not expose that setting in its environment-variable form. Adding `ecosystems` to `SEARXNG_ENABLED_ENGINES` alone is insufficient, and `SEARXNG_CONTACT_URL` does not replace `contact_email`.

## Learn more

- [Migrate SearXNG to the new architecture](searxng-migration.md): Preserve browser preferences when replacing the legacy app.
- [Manage application environment variables](../manual/olares/settings/manage-app-env.md): Edit and apply application configuration.
- [Shared applications](../manual/olares/market/shared-apps.md): Understand administrator and member access.
- [SearXNG search syntax](https://docs.searxng.org/user/search-syntax.html): Narrow searches with language, category, and engine selectors.
