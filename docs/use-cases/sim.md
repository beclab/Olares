---
outline: [2, 3]
description: Set up Sim on Olares and connect a deployed workflow to Lares using the Sim Workflow MCP endpoint and a Sim API key.
head:
  - - meta
    - name: keywords
      content: "Olares, Sim, workflows, Sim Workflow MCP, Lares"
app_version: "0.1.8"
doc_version: "1.0"
doc_updated: "2026-12-15"
---

# Set up Sim on Olares

Sim is a visual tool for automating tasks. In a [Sim workspace](https://docs.sim.ai/platform/workspaces), you can connect blocks on a canvas to build a workflow or describe the task to [Sim Chat](https://docs.sim.ai/chat).

On Olares, you can also publish a workflow as a tool for Lares. For example, Lares can send a support request to Sim and get back the issue category and priority.

## Configuration

Install **Sim** from Market on Olares 1.12.7 or later. Open Sim from Launchpad and sign in or create a Sim account.

| Feature | Setup on Olares |
|:---|:---|
| [Sim Chat](https://docs.sim.ai/platform/self-hosting/chat#use-the-sim-hosted-service) | Sim hosts the model. To use Chat, [create a Chat key](https://www.sim.ai/selfhost/settings/chat-keys) with a Sim Cloud account that has a paid plan or credits. Set `COPILOT_API_KEY` in [Sim’s environment variables](../manual/olares/settings/manage-app-env.md#edit-an-application-specific-variable) on Olares. |
| Workflow models | Configure the provider in the [Agent block](https://docs.sim.ai/workflows/blocks/agent). Sim doesn't automatically use Router's default chat model. |
| [Workspace invitations](https://docs.sim.ai/platform/permissions#invite-someone-to-a-workspace) | Configure [SMTP](../developer/develop/app-env-vars.md#smtp-settings) in [Olares system environment variables](../manual/manage-system-env.md). Invitees need access to the private Sim entrance. |
| Workspace files | [Download a file from Olares Files](../manual/olares/files/add-edit-download.md#download-files), then [upload it to Sim](https://docs.sim.ai/files#upload-or-create-a-file) under **Files** > **Upload**. The copy won't sync with the original. |

## Connect MCP clients (optional)

You need workspace admin access and a deployed workflow to [publish it as an MCP tool](https://docs.sim.ai/workflows/deployment/mcp).

All MCP clients, including Lares, must use the **Sim Workflow MCP** entrance to connect to your workflow tools.

### Prepare the MCP server URL and API key

1. Open the workflow and go to **Deploy** > **MCP**. If you don't have a server yet, click **Create MCP Server**, enter a name, set **Access** to **Private**, and click **Add Server**.
2. Enter a tool name and description. Under **Servers**, select the private MCP server and click **Save Tool**.
3. In Sim **Settings** > **MCP servers**, select that server. Copy the full **URL** from **Details**. It uses the Sim editor's hostname.
4. Open Olares **Settings** > **Applications** > **Sim**. Under **Entrances**, select **Sim Workflow MCP** and copy the hostname from **Endpoint**.
5. In the URL copied from **Details**, replace only the hostname with the **Sim Workflow MCP** hostname. Keep `https://` and the complete path, including the server ID already present in that URL. The resulting server URL has this format.

   ```text
   https://<mcp-entrance-host>/api/mcp/serve/<server-id>
   ```

6. [Create a Sim workspace API key](https://docs.sim.ai/api-reference/authentication#create-and-store-a-key) for the workspace containing your MCP server. The private server requires this key in the `X-API-Key` header.

### Connect the server in Lares

1. In [Lares](lares.md), open **Settings** > **MCP** > **Add server**. Name the server `sim`, select **Streamable HTTP**, and paste the complete URL from step 5 into **MCP URL**.
2. In **Headers**, enter the following JSON with your Sim workspace key.

   ```json
   {"X-API-Key": "<your-sim-api-key>"}
   ```

3. Click **Save**. Check the tool list for your workflow.

## Learn more

- [Build your first workflow](https://docs.sim.ai/getting-started)
- [Connect blocks and pass data](https://docs.sim.ai/workflows)
