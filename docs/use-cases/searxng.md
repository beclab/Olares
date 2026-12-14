---
outline: [2, 3]
description: Use SearXNG on Olares to search the web, connect AI applications, and configure default search languages and engines.
head:
  - - meta
    - name: keywords
      content: Olares, SearXNG, web search, self-hosted search, Lares, Vane, Open WebUI, search language
app_version: "1.1.15"
doc_version: "2.0"
doc_updated: "2026-12-14"
---

# Use SearXNG for web search

SearXNG is a self-hosted metasearch engine that combines results from multiple search services. On Olares, you can search in its web interface or connect it to AI applications that need web sources.

## Learning objectives

In this guide, you will learn how to:

- Install SearXNG and search from its web interface.
- Set browser preferences and shared service defaults.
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

   ![SearXNG search results for Olares documentation](/images/manual/use-cases/searxng-search-result.png#bordered){width=95%}

3. Open a result to visit its source page. Use the category tabs to switch between result types.

## Set your search preferences

Open **Preferences** to adjust how SearXNG searches and displays results. Your choices are saved in your browser's cookies.

1. Open **Preferences** in SearXNG.
2. Adjust the settings you need:

   | Tab | What you can do |
   |:---|:---|
   | **General** | Set default categories, search language, and search behavior. |
   | **User interface** | Adjust the interface language and appearance. |
   | **Privacy** | Configure how search requests and images are handled. |
   | **Engines** | Choose the search engines to use in each category. |
   | **Special Queries** | View built-in query commands and examples. |
   | **Cookies** | View saved preferences, or copy and restore a preferences hash. |

3. Click **Save** after changing settings.

## Set defaults for the shared service

Administrators can optionally set the shared instance's default search language, engine selection, and public contact details in Olares Settings.

For language codes, open SearXNG's **Preferences** > **General** > **Search language**. Each language shows its code in square brackets, such as `en-US` or `zh-CN`. Engine names are listed under **Preferences** > **Engines**.

1. Open Olares Settings and go to **Applications** > **SearXNG** > **Manage environment variables**.
2. Click the edit icon beside a variable and enter a value using the format below:

   | Variable | Value format and behavior | Example |
   |:---|:---|:---|
   | `SEARXNG_DEFAULT_LANGUAGE` | A supported language code for the default search language. The default is `all` for no language preference. Leaving the field blank also uses `all`. | `en-US` |
   | `SEARXNG_ENABLED_ENGINES` | Engine names separated by commas, to enable by default. Leave blank to keep the packaged defaults. Engines requiring credentials or additional settings need those configured separately. | `bing` |
   | `SEARXNG_DISABLED_ENGINES` | Engine names separated by commas, to disable by default. Leave blank to add no overrides. Disabling takes precedence when an engine appears in both lists. | `duckduckgo,qwant` |
   | `SEARXNG_CONTACT_URL` | A public administrator contact page URL or `mailto:` address. SearXNG displays it as a contact link and includes it in requests to Wikimedia. Wikipedia, Wikidata, and OpenStreetMap require this setting in the current package. | `https://example.com/contact` |

3. Click **Confirm** for each edit, then **Apply**. SearXNG restarts to apply the changes, briefly interrupting searches from connected applications.

## Connect AI applications {#connect-ai-applications}

SearXNG supplies titles, URLs, and snippets to AI applications. The application uses a language model to generate an answer and a page-reading tool when it needs full page content.

Applications can connect to SearXNG directly or use a SearXNG search provider configured in Router. The guides below show examples of these integrations.

To get the SearXNG address:

1. Open Olares Settings and go to **Applications** > **SearXNG** > **Entrances**.
2. Select **SearXNG** and copy its HTTPS **Endpoint** URL.

| Application | Connection shown in the guide | Guide |
|:---|:---|:---|
| Lares | Add SearXNG as a search provider in Router, then select that service in Lares. | [Research the web with Lares](lares-web-research.md) |
| Vane (Perplexica) | Enter the instance endpoint in Vane's **SearXNG URL** field. | [Set up Vane](perplexica.md#connect-searxng) |
| Open WebUI | Select SearXNG as the web search engine and append `/search?q=<query>` to the endpoint. | [Enable web search in Open WebUI](openwebui-search.md#enable-web-search-1) |
| OpenClaw | Use the endpoint as the **SearXNG Base URL** when configuring the search plugin. | [Enable web search in OpenClaw](openclaw-web-access.md) |
| Local Deep Research | Enter the endpoint as the SearXNG URL during installation. | [Set up Local Deep Research](local-deep-research.md#prepare-the-searxng-connection) |

## FAQs

### Why are there no results, or only some results?

Search engines can reject requests, require a CAPTCHA, or time out. SearXNG can still return results from engines that respond successfully.

1. Open SearXNG and repeat the query to check whether the problem also occurs outside the AI application.
2. Review any engine errors shown with the results. Check **Preferences** > **Engines** to confirm the engines you want are enabled.
3. For a CAPTCHA, rate limit, or timeout, try another available engine or retry later. For Wikipedia, Wikidata, or OpenStreetMap, ask the administrator to check `SEARXNG_CONTACT_URL`.
4. If SearXNG returns results but the AI application does not, check the application's SearXNG address and connection settings using the integration guide above.

### Why does DuckDuckGo still require a CAPTCHA after upgrading?

SearXNG `2026.12.6-8db8dcca1` fixes a default request-header issue that could trigger DuckDuckGo CAPTCHAs. DuckDuckGo can still challenge or limit requests for other reasons. Try another available engine or retry later.

### Why is ecosyste.ms missing from the engine list?

The bundled SearXNG version includes the `ecosystems` engine for software package searches. It is inactive by default and requires an engine-specific `contact_email` setting before it can be used. The current Olares environment-variable form has no field for this setting.

## Learn more

- [Migrate SearXNG to the new architecture](searxng-migration.md): Preserve browser preferences when replacing the legacy app.
- [Manage application environment variables](../manual/olares/settings/manage-app-env.md): Edit and apply application configuration.
- [Shared applications](../manual/olares/market/shared-apps.md): Understand administrator and member access.
- [SearXNG search syntax](https://docs.searxng.org/user/search-syntax.html): Narrow searches with language, category, and engine selectors.
