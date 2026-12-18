---
outline: [2, 3]
description: Connect Global Situation Dashboard to Lares and query news and regional developments through conversation.
head:
  - - meta
    - name: keywords
      content: "Olares, Global Situation Dashboard, World Monitor, news dashboard, Olares Router, Lares, MCP"
app_version: "1.0.2"
doc_version: "3.0"
doc_updated: "2026-12-18"
---

# Use Global Situation Dashboard in Lares

Global Situation Dashboard brings public news, conflicts, disasters, markets, and infrastructure signals together on an interactive map. Connect its MCP tools to Lares to query these data sources through conversation and review their sources and update times.

## Prerequisites

- An AMD64 device running Olares 1.12.7 or later.
- [Olares Router](./olares-router.md) and [Lares](lares.md#prepare-the-model) installed on the same Olares device, with a model that supports tool calls available in Lares.

## Connect Global Situation Dashboard to Lares

Global Situation Dashboard generates an MCP key on first install, so you do not need to create a custom key for this connection.

1. In Market, search for Global Situation Dashboard. Click **Get**, then **Install**, and wait for installation to complete.
2. Open Global Situation Dashboard from Launchpad and click **MCP Setup** at the top right. In a narrow window, look for the plug icon beside the settings gear.
3. In Lares, go to **Settings** > **MCP** and click **Add server**. Enter `gsd-dashboard` for **Server name** and select **Streamable HTTP** for **Transport**.
4. In Global Situation Dashboard's **MCP Setup** dialog, click **Copy URL**. Paste it into **MCP URL** in Lares. The copied URL already includes `/api/mcp`.
5. Click **Copy JSON** in Global Situation Dashboard. In Lares, select the entire `{}` in **Headers** and paste the complete JSON object. The JSON includes the generated key.
6. Click **Save** in Lares. Check that the server's tool list includes Global Situation Dashboard's query tools.

Once connected, start a new chat and select a model that supports tool calls. Describe what you need, for example: “Use Global Situation Dashboard to summarize recent news about Germany and include the original links.” Review the sources and timestamps in the response, and open the original reports for more detail.

If a pasted field stays empty or shows old text, click **Paste not working? Open in a separate window** in **MCP Setup**. Copy and check each value in Lares before copying the next one. Keep the Headers JSON out of chats and shared documents.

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

Global Situation Dashboard keeps collecting data in the background after you close its window. Some results might be empty during initial collection. Try again later. If the panel uses a provider that requires a key, add that provider's credential in [Global Situation Dashboard's environment variables](../manual/olares/settings/manage-app-env.md#edit-an-application-specific-variable). A working MCP connection does not guarantee that every upstream data source has returned records.

## Learn more

- [World Monitor MCP tools reference](https://github.com/koala73/worldmonitor/blob/main/docs/mcp-tools-reference.mdx): Tool purposes, parameters, and data freshness. Use the tool list loaded in Lares to see what your installation provides.
