---
outline: [2, 3]
description: 在 Olares 中开启 RAGFlow 的独立 MCP 入口，用 RAGFlow API 密钥连接客户端并检查知识库检索工具。
head:
  - - meta
    - name: keywords
      content: "Olares, RAGFlow, MCP, 知识检索, API 密钥"
app_version: "1.0.38"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/ragflow.md)为准。
:::

# 将 RAGFlow 接入 MCP 客户端

RAGFlow 在 Olares 上有两个入口。通过 **RAGFlow** 网页入口管理知识库，通过 **RAGFlow MCP** 入口连接 AI 助手。MCP 服务默认关闭。

## 开启 MCP

1. 在 Olares 1.12.7 或更高版本的应用市场安装 **RAGFlow**，从启动台打开应用，注册或登录账号。
2. 点击头像进入个人设置，打开 **API** 页面。使用有权访问知识库的账号[创建 RAGFlow API 密钥](https://ragflow.io/docs/acquire_ragflow_api_key)。
3. 在 Olares 设置中打开 [RAGFlow 的环境变量](../manual/olares/settings/manage-app-env.md)，将 `MCP_ENABLED` 设为 `true`，保存后等待应用重启。
4. 打开**设置** > **应用** > **RAGFlow** > **入口**，选择 **RAGFlow MCP**，复制**端点**中的 HTTPS 地址。这个入口不会显示在启动台。如果刚升级应用，也请核对当前网页入口，原来的地址可能已变更。

## 连接客户端并检查检索工具

1. 使用桌面客户端时，先开启 [LarePass VPN](../manual/larepass/private-network.md)。添加 Streamable HTTP 服务器，地址填 `https://<ragflow-mcp-host>/mcp`，将域名替换为 MCP 端点的域名。使用 SSE 客户端时，将末尾路径改为 `/sse`。
2. 将 `Authorization` 请求头设为 `Bearer <ragflow-api-key>`，把 `<ragflow-api-key>` 替换为刚创建的 RAGFlow 密钥。保存并刷新工具列表。
3. 确认列表中出现 `ragflow_retrieval`。如果知识库中已有完成索引的文档，可以让助手查找其中的一条具体信息。

## 了解更多

- [选择 RAGFlow MCP 端点并配置认证](https://ragflow.io/docs/use_ragflow_as_mcp_server#choose-an-endpoint)
