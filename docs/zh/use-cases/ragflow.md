---
outline: [2, 3]
description: 在 Olares 上将 RAGFlow 个人版或 RAGFlow Shared 接入 MCP 客户端，使用 API 密钥连接并检查知识库检索。
head:
  - - meta
    - name: keywords
      content: "Olares, RAGFlow, RAGFlow Shared, MCP, 知识检索, API 密钥"
app_version: "1.0.41"
doc_version: "1.2"
doc_updated: "2026-12-30"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/ragflow.md)为准。
:::

# 将 RAGFlow 接入 MCP 客户端

通过 MCP 客户端，你可以直接检索 RAGFlow 知识库。MCP 入口默认关闭，不显示在启动台中。

## 选择应用

两个应用均要求 Olares 1.12.7 或更高版本。请选择存放目标文档的应用。两个应用的账号、数据和 API 密钥相互独立。

| 应用 | 安装和授权 | MCP 入口 |
| --- | --- | --- |
| **RAGFlow** | 自行从应用市场安装个人实例。 | **RAGFlow MCP** |
| **RAGFlow Shared** | 管理员为团队安装一个实例并管理应用访问权限。知识库权限在 RAGFlow 中设置。 | **RAGFlow Shared MCP** |

:::warning 从 RAGFlow 个人版 0.27.2 升级到 1.1.0
1. 等待文档处理完成，暂停编辑和定时导入。
2. 备份数据库、文件和凭据。参照[恢复指南](https://github.com/beclab/apps/blob/main/ragflow/RECOVERY.md)，确认应用和数据库所在的存储卷有足够空间用于自动备份和迁移。
3. 升级后，重新启动被取消的解析任务，重新配置旧版 Tag 数据集中的标签文件。如果使用通义千问，请在**模型提供商**中重新选择所在区域的 **Base URL** 并保存。

如果迁移中断，请保留应用和备份，不要降级或卸载 RAGFlow。即使选择保留文件，卸载也可能删除数据库。
:::

:::info RAGFlow Shared
如果使用的是 Chart 1.0.40 的共享实例，请联系管理员单独安排数据导出和导入。
:::

## 开启 MCP

1. 从启动台打开所选应用，登录或注册账号。如果是新建的知识库，请先配置对话和嵌入模型，再上传并解析文档。
2. 打开账号菜单，选择 **API**。使用有权访问知识库的账号[创建 API 密钥](https://ragflow.io/docs/acquire_ragflow_api_key)。
3. 在 Olares 设置中打开所选应用的[环境变量](../manual/olares/settings/manage-app-env.md)，将 `MCP_ENABLED` 设为 `true`，保存后等待应用重启。如果使用 **RAGFlow Shared**，请联系管理员完成这一步。
4. 前往**设置** > **应用**，选择对应应用，打开**入口**。找到上表中的 MCP 入口，复制**端点**中的 HTTPS 地址。如果你无权查看这些设置，请联系管理员获取地址。

## 连接客户端并检查检索工具

1. 使用桌面客户端时，先开启 [LarePass VPN](../manual/larepass/private-network.md)。添加 Streamable HTTP 服务器，地址填 `https://<ragflow-mcp-host>/mcp`，将域名替换为 MCP 端点的域名。使用 SSE 客户端时，将末尾路径改为 `/sse`。
2. 将 `Authorization` 请求头设为 `Bearer <ragflow-api-key>`，把 `<ragflow-api-key>` 替换为刚创建的 RAGFlow 密钥。保存并刷新工具列表。
3. 确认列表中出现 `ragflow_retrieval`。如果知识库中已有完成索引的文档，请让助手查找其中一条具体信息。确认助手调用了 `ragflow_retrieval`，再将返回的段落与原文对照。

## 了解更多

- [选择 RAGFlow MCP 端点并配置认证](https://ragflow.io/docs/v1.1.0/use_ragflow_as_mcp_server#choose-an-endpoint)
