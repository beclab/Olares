---
outline: [2, 3]
description: Connect RAGFlow or RAGFlow Shared to an MCP client on Olares, authenticate with an API key, and check knowledge retrieval.
head:
  - - meta
    - name: keywords
      content: "Olares, RAGFlow, RAGFlow Shared, MCP, knowledge retrieval, API key"
app_version: "1.0.41"
doc_version: "1.2"
doc_updated: "2026-12-30"
---

# Connect RAGFlow to an MCP client

Use RAGFlow to search your knowledge bases from an MCP client. The MCP entrance is hidden from Launchpad and disabled by default.

## Choose an installation

Both apps require Olares 1.12.7 or later. Choose the instance that holds your documents. The two apps have separate accounts, data, and API keys.

| App | Who installs it | MCP entrance |
| --- | --- | --- |
| **RAGFlow** | You install your own instance from Market. | **RAGFlow MCP** |
| **RAGFlow Shared** | An administrator installs one instance for the team and manages app access. Grant knowledge base access in RAGFlow. | **RAGFlow Shared MCP** |

:::warning Upgrading a personal installation from 0.27.2 to 1.1.0
1. Wait for document processing to finish. Pause edits and scheduled imports.
2. Back up your database, files, and credentials. Follow the [recovery guide](https://github.com/beclab/apps/blob/main/ragflow/RECOVERY.md) to check that the app and database volumes have room for the automatic backup and migration.
3. After the upgrade, restart canceled parsing jobs and reconfigure files from legacy Tag datasets. For Tongyi-Qianwen, select your regional **Base URL** again under **Model providers** and save.

If migration stops, keep the app and backups intact. Do not downgrade or uninstall RAGFlow. Uninstalling can delete the database even if you keep the files.
:::

:::info RAGFlow Shared
If you use the shared installation on chart 1.0.40, arrange a separate data export and import with your administrator.
:::

## Enable MCP

1. Open the selected app from Launchpad and sign in or create an account. For a new knowledge base, configure chat and embedding models, then upload and parse your documents.
2. Open the account menu and select **API**. [Create an API key](https://ragflow.io/docs/acquire_ragflow_api_key) with an account that can access the knowledge base.
3. In Olares Settings, open the selected app's [environment variables](../manual/olares/settings/manage-app-env.md). Set `MCP_ENABLED` to `true`, save, and wait for the app to restart. For **RAGFlow Shared**, ask the administrator to complete this step.
4. Go to **Settings** > **Applications**, select the app, and open **Entrances**. Copy the HTTPS **Endpoint** of the MCP entrance listed above. If you can't access these settings, ask the administrator for the endpoint.

## Connect the client and check the retrieval tool

1. For a desktop client, enable [LarePass VPN](../manual/larepass/private-network.md). Add a Streamable HTTP server at `https://<ragflow-mcp-host>/mcp` using the MCP endpoint hostname. For an SSE client, use `/sse` instead.
2. Set the `Authorization` header to `Bearer <ragflow-api-key>` using your RAGFlow key. Save and refresh the tool list.
3. Look for `ragflow_retrieval`. If you have indexed documents, ask the assistant to look up a specific fact. Check that it calls `ragflow_retrieval` and that the returned passage matches the source document.

## Learn more

- [Choose an MCP endpoint and authenticate with RAGFlow](https://ragflow.io/docs/v1.1.0/use_ragflow_as_mcp_server#choose-an-endpoint)
