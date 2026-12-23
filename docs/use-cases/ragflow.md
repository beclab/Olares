---
outline: [2, 3]
description: Enable the dedicated RAGFlow MCP entrance on Olares, authenticate with a RAGFlow API key, and check for the retrieval tool.
head:
  - - meta
    - name: keywords
      content: "Olares, RAGFlow, MCP, knowledge retrieval, API key"
app_version: "1.0.38"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

# Connect RAGFlow to an MCP client

RAGFlow has two entrances on Olares. Use **RAGFlow** to manage knowledge bases in your browser. Use **RAGFlow MCP** to connect an assistant. The MCP service is off by default.

## Enable MCP

1. Install **RAGFlow** from Market on Olares 1.12.7 or later. Open it from Launchpad and create an account or sign in.
2. Open your profile settings and go to **API**. [Create a RAGFlow API key](https://ragflow.io/docs/acquire_ragflow_api_key) for the account that has access to your knowledge base.
3. In Olares Settings, open [RAGFlow's environment variables](../manual/olares/settings/manage-app-env.md), set `MCP_ENABLED` to `true`, and save. Wait for RAGFlow to restart.
4. Go to **Settings** > **Applications** > **RAGFlow** > **Entrances**. Select **RAGFlow MCP** and copy its HTTPS **Endpoint**. This entrance is hidden from Launchpad. If you upgraded, check the current web entrance too, as its address may have changed.

## Connect the client and check the retrieval tool

1. For a desktop client, enable [LarePass VPN](../manual/larepass/private-network.md). Add a Streamable HTTP server at `https://<ragflow-mcp-host>/mcp` using the MCP endpoint hostname. For an SSE client, use `/sse` instead.
2. Set the `Authorization` header to `Bearer <ragflow-api-key>` using your RAGFlow key. Save and refresh the tool list.
3. Look for `ragflow_retrieval`. If you have indexed documents, ask the assistant to find a fact from one of them.

## Learn more

- [Choose an MCP endpoint and authenticate with RAGFlow](https://ragflow.io/docs/use_ragflow_as_mcp_server#choose-an-endpoint)
