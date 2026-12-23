---
outline: [2, 3]
description: Connect an MCP client to ShowDoc on Olares with a user token and the dedicated ShowDoc MCP entrance.
head:
  - - meta
    - name: keywords
      content: "Olares, ShowDoc, MCP, project documentation, access token"
app_version: "1.0.21"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

# Connect ShowDoc to an MCP client

Use **ShowDoc** to manage documents in your browser. The separate **ShowDoc MCP** entrance lets an AI assistant work with the projects your token can access.

## Get the ShowDoc token and MCP endpoint

1. Install **ShowDoc** from Market on Olares 1.12.7 or later. Open it from Launchpad, finish setup if prompted, and sign in.
2. Create a test project with one page. In the user center, open token management and create an AI access token. Limit permissions to what the assistant needs.
3. Open Olares **Settings** > **Applications** > **ShowDoc**. Under **Entrances**, select **ShowDoc MCP** and copy its HTTPS **Endpoint**. This entrance has no Launchpad icon.

## Test the connection

1. On the computer running your MCP client, enable [LarePass VPN](../manual/larepass/private-network.md).
2. Add a Streamable HTTP server. Use `https://<showdoc-mcp-host>/mcp.php`, replacing the hostname with the one from **ShowDoc MCP**. If ShowDoc generated a URL with the web hostname, replace that hostname.
3. Set the `Authorization` header to `Bearer <user-token>` using the token you created. Save the connection.
4. Ask the assistant to list available projects using `list_items`. Check that your test project appears.

## Learn more

- [Configure an MCP client with a ShowDoc access token](https://www.showdoc.com.cn/p/d974cb91609ffecba40153354794bd75)
