---
outline: [2, 3]
description: 在 Olares 上配置 Sim，使用 Sim Workflow MCP 入口和 Sim API 密钥，让 Lares 调用已部署的工作流。
head:
  - - meta
    - name: keywords
      content: "Olares, Sim, 工作流, Sim Workflow MCP, Lares"
app_version: "0.1.8"
doc_version: "1.0"
doc_updated: "2026-12-15"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/sim.md)为准。
:::

# 在 Olares 上配置 Sim

Sim 是一款可视化工作流工具。你可以在 [Sim 工作区](https://docs.sim.ai/platform/workspaces)的画布上连接不同的模块来自动处理任务，也可以向 [Sim Chat](https://docs.sim.ai/chat) 描述需求，让它帮你搭建工作流。

在 Olares 上，你还可以把工作流发布为工具，供 Lares 调用。例如，Lares 可以把一条客服工单交给 Sim 处理，获取问题分类和优先级。

## 配置选项

Sim 需要 Olares 1.12.7 或更高版本。在应用市场安装 **Sim** 后，从启动台打开应用，登录或注册 Sim 账号。

| 功能 | 在 Olares 上的配置方法 |
|:---|:---|
| [Sim Chat](https://docs.sim.ai/platform/self-hosting/chat#use-the-sim-hosted-service) | 模型由 Sim 托管。要使用 Chat，请用已订阅付费套餐或有可用额度的 Sim Cloud 账号[创建 Chat 密钥](https://www.sim.ai/selfhost/settings/chat-keys)，然后在 Olares 的 [Sim 应用环境变量](../manual/olares/settings/manage-app-env.md#编辑应用专属变量)中设置 `COPILOT_API_KEY`。 |
| 工作流调用模型 | 在 [Agent 模块](https://docs.sim.ai/workflows/blocks/agent)中配置模型服务提供商。Sim 不会自动使用 Olares Router 中的默认对话模型。 |
| [邀请工作区成员](https://docs.sim.ai/platform/permissions#invite-someone-to-a-workspace) | 在 [Olares 系统环境变量](../manual/manage-system-env.md)中配置 [SMTP](../developer/develop/app-env-vars.md#smtp-设置)。受邀者还需要有权访问 Sim 私有入口。 |
| 工作区文件 | 先[从 Olares 文件管理器下载文件](../manual/olares/files/add-edit-download.md#下载文件)，再到 Sim 工作区的 **Files** > **Upload** [上传文件](https://docs.sim.ai/files#upload-or-create-a-file)。Sim 保存的是副本，原文件的修改不会自动同步。 |

## 连接 MCP 客户端（可选）

要[将工作流发布为 MCP 工具](https://docs.sim.ai/workflows/deployment/mcp)，你需要拥有 Sim 工作区的管理员权限，并先部署工作流。

包括 Lares 在内的所有 MCP 客户端，都必须通过 **Sim Workflow MCP** 入口连接你的工作流工具。

### 准备 MCP 服务器地址和 API 密钥

1. 打开工作流，进入 **Deploy** > **MCP**。如果还没有服务器，点击 **Create MCP Server**，输入名称，将 **Access** 设为 **Private**，再点击 **Add Server**。
2. 填写工具名称和描述，在 **Servers** 下选择私有 MCP 服务器，点击 **Save Tool**。
3. 在 Sim 的 **Settings** > **MCP servers** 中选择刚才的服务器，复制 **Details** 标签页中显示的完整 **URL**。这个地址使用的是 Sim 工作台的域名。
4. 打开 Olares **设置** > **应用** > **Sim**，在**入口**下选择 **Sim Workflow MCP**，复制**端点**中的域名。
5. 将从 **Details** 复制的 URL 中的域名替换为 **Sim Workflow MCP** 入口的域名。保留 `https://` 和完整路径，包括原 URL 中已有的服务器 ID。替换后的完整服务器地址格式如下。

   ```text
   https://<mcp-entrance-host>/api/mcp/serve/<server-id>
   ```

6. 为 MCP 服务器所在的工作区[创建 Sim 工作区 API 密钥](https://docs.sim.ai/api-reference/authentication#create-and-store-a-key)。连接私有服务器时，必须在 `X-API-Key` 请求头中提供该密钥。

### 在 Lares 中连接服务器

1. 在 [Lares](lares.md) 中打开 **Settings** > **MCP** > **Add server**。将服务命名为 `sim`，选择 **Streamable HTTP**，将第 5 步得到的完整地址粘贴到 **MCP URL**。
2. 在 **Headers** 中填入以下内容，将占位符替换为 Sim 工作区的 API 密钥。

   ```json
   {"X-API-Key": "<your-sim-api-key>"}
   ```

3. 点击 **Save**，确认该服务的工具列表中出现了你的工作流。

## 了解更多

- [搭建第一个工作流](https://docs.sim.ai/getting-started)
- [连接模块并在模块之间传递数据](https://docs.sim.ai/workflows)
