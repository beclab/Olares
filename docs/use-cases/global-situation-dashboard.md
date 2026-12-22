---
outline: [2, 3]
description: Connect Global Situation Dashboard to Lares and query news and regional developments through conversation.
head:
  - - meta
    - name: keywords
      content: "Olares, Global Situation Dashboard, World Monitor, news dashboard, Olares Router, Lares, MCP"
app_version: "1.0.3"
doc_version: "3.1"
doc_updated: "2026-12-18"
---

# Use Global Situation Dashboard in Lares

Global Situation Dashboard brings together news, conflicts, natural disasters, market data, and infrastructure updates on an interactive world map.

On Olares, the dashboard collects data in the background. By default, it uses Olares Router to classify news and generate briefings. Connect it to Lares through MCP to ask about recent events in a region and follow links to the original reports.

## Prerequisites

- An AMD64 device running Olares 1.12.7 or later.
- [Olares Router](./olares-router.md) and [Lares](lares.md#prepare-the-model) installed on the same Olares device, with a model that supports tool calls available in Lares.

## Connect Global Situation Dashboard to Lares

Global Situation Dashboard generates an MCP key on first install, so you do not need to create a custom key for this connection.

1. In Market, search for Global Situation Dashboard. Click **Get**, then **Install**, and wait for installation to complete.
2. Open Global Situation Dashboard from Launchpad and click **MCP Setup** at the top right. In a narrow window, look for the plug icon beside the settings gear.
3. In Lares, go to **Settings** > **MCP** and click **Add server**. Enter a **Server name** such as `gsd-dashboard` and select **Streamable HTTP** for **Transport**.
4. In the **MCP Setup** dialog, click **Copy URL**. Paste the URL into **MCP URL** in Lares. It already includes `/api/mcp`.
5. In **MCP Setup**, click **Copy JSON**. In Lares, replace the entire `{}` in **Headers** with the copied JSON. It includes your MCP key.

   :::tip
   If a field stays empty or shows an old value, click **Paste not working? Open in a separate window** in **MCP Setup**. Copy and paste each value separately, checking it in Lares before copying the next one. Keep the Headers JSON out of chats and shared documents.
   :::

6. Click **Save** in Lares. Check that the server's tool list includes Global Situation Dashboard's query tools.

Start a new chat in Lares, select a model that supports tool calls, and try this prompt.

> Use Global Situation Dashboard to summarize recent news about Germany. Include links to the original reports.

Check that Lares calls a Global Situation Dashboard tool. Review the sources and timestamps in the response.

:::details Optional: Use separate MCP keys
To give agents separate MCP rate limits, follow [Edit an application-specific variable](../manual/olares/settings/manage-app-env.md#edit-an-application-specific-variable) to open the environment settings for Global Situation Dashboard. Enter comma-separated keys in `WORLDMONITOR_VALID_KEYS` and save. Keep any existing custom keys still in use.

Custom keys replace the generated key and also enable REST API access. **MCP Setup** shows only the first custom key. For another key, replace only the value of `X-WorldMonitor-Key` in that client's **Headers**. Update clients that used the generated key.
:::

## FAQs

### Why can I chat with Lares but see no Global Situation Dashboard tool calls?

Check that the model selected in Lares supports tool calls. Check that the MCP server's tool list has loaded. Start a new chat after saving, and mention Global Situation Dashboard in your request.

### Why do I see a sign-in page or a 401 response?

A sign-in page usually means you used the Global Situation Dashboard page or its key-window address instead of the copied **MCP URL**. Copy it again from **MCP Setup**. For a `401` response, copy the complete **Headers JSON** into Lares again. If you configured custom keys, check that the client's key is still in `WORLDMONITOR_VALID_KEYS`.

### Why is a panel or tool result empty?

The first round of data collection can take over an hour. Some panels and tool results may be empty during this time. You can close the dashboard window and check again later.

If a panel still shows no data, check whether its data provider requires an API key. You can add the key in [Global Situation Dashboard's environment variables](../manual/olares/settings/manage-app-env.md#edit-an-application-specific-variable).

## Learn more

- [World Monitor MCP tools reference](https://www.worldmonitor.app/docs/mcp-tools-reference) explains what each tool does, which parameters it accepts, and how often the data updates. Use the tool list loaded in Lares to see what your installation provides.
