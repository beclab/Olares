---
outline: [2, 3]
description: 将 Global Situation Dashboard 接入 Lares，通过对话查询新闻和各地动态。
head:
  - - meta
    - name: keywords
      content: "Olares, Global Situation Dashboard, World Monitor, 新闻看板, Olares Router, Lares, MCP"
app_version: "1.0.2"
doc_version: "3.0"
doc_updated: "2026-12-18"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/global-situation-dashboard.md)为准。
:::

# 在 Lares 中使用 Global Situation Dashboard

Global Situation Dashboard 在交互式地图上汇集公开新闻、冲突、灾害、市场和基础设施信息。将 Global Situation Dashboard 的 MCP 工具接入 Lares 后，你可以通过对话查询这些数据，并查看返回的来源和更新时间。

## 前提条件

- 一台运行 Olares 1.12.7 或更高版本的 AMD64 设备。
- 已在同一台 Olares 设备上安装 [Olares Router](./olares-router.md) 和 [Lares](lares.md#准备模型)，并为 Lares 准备好支持工具调用的模型。

## 将 Global Situation Dashboard 接入 Lares

首次安装 Global Situation Dashboard 时，系统会自动生成一把 MCP 密钥，连接 Lares 无需先创建自定义密钥。

1. 在 Market 搜索 Global Situation Dashboard，点击**获取**，然后点击**安装**，等待安装完成。
2. 从启动台打开 Global Situation Dashboard，点击右上角的 **MCP 接入**。窗口较窄时，可在设置齿轮旁找到插头图标。
3. 在 Lares 中进入 **Settings** > **MCP**，点击 **Add server**。在 **Server name** 中输入 `gsd-dashboard`，在 **Transport** 中选择 **Streamable HTTP**。
4. 回到 Global Situation Dashboard 的 **MCP 接入**窗口，点击**复制地址**，粘贴到 Lares 的 **MCP URL**。复制的地址已包含 `/api/mcp`。
5. 在 Global Situation Dashboard 中点击**复制 JSON**。在 Lares 的 **Headers** 中全选原有的 `{}`，粘贴完整的 JSON。该 JSON 包含自动生成的密钥。
6. 在 Lares 中点击 **Save**，确认该服务的工具列表中出现了 Global Situation Dashboard 的查询工具。

连接后，新建对话并选择支持工具调用的模型。你可以直接描述需求，例如：“用 Global Situation Dashboard 帮我整理德国最近的新闻，附上原文链接。”查看回答中的来源和时间，需要进一步了解时打开原文。

如果粘贴后字段为空或仍显示旧内容，请在 **MCP 接入**窗口中点击**无法粘贴？在独立窗口打开**。从独立窗口逐项复制，每次粘贴后先核对内容。不要将 Headers JSON 发进对话或共享文档。

:::details 可选：使用不同的 MCP 密钥
如需为多个智能体分别计算 MCP 调用额度，按照[编辑应用专属变量](../manual/olares/settings/manage-app-env.md#编辑应用专属变量)的步骤，打开 Global Situation Dashboard 的环境变量设置。在 `WORLDMONITOR_VALID_KEYS` 中填入以英文逗号分隔的密钥并保存，同时保留仍在使用的自定义密钥。

自定义密钥会替换自动生成的密钥，并启用 REST API 访问。**MCP 接入**只显示第一把自定义密钥。如需使用其他密钥，只替换相应客户端 **Headers** 中 `X-WorldMonitor-Key` 的值。原来使用自动密钥的客户端也需要更新。
:::

## 常见问题

### Lares 能聊天，为什么看不到 Global Situation Dashboard 的工具调用？

检查 Lares 当前选择的模型是否支持工具调用。检查 MCP 服务的工具列表是否已加载。保存后新建对话，并在提问中说明要使用 Global Situation Dashboard。

### 为什么会看到登录页面或收到 401 响应？

看到登录页面通常说明填入的是 Global Situation Dashboard 网页或密钥窗口地址，而不是从 **MCP 接入**复制的 **MCP URL**。请重新复制地址。收到 `401` 时，重新将完整的 **Headers JSON** 复制到 Lares。如果配置了自定义密钥，请确认客户端使用的密钥仍在 `WORLDMONITOR_VALID_KEYS` 中。

### 为什么面板或工具结果为空？

Global Situation Dashboard 关闭窗口后仍会在后台采集数据。首次采集期间，部分结果可能暂时为空，稍后可重试。如果该面板依赖需要密钥的数据源，请在 Global Situation Dashboard 的[应用环境变量](../manual/olares/settings/manage-app-env.md#编辑应用专属变量)中添加相应凭据。MCP 连接成功不代表所有上游数据源都已返回记录。

## 了解更多

- [World Monitor MCP 工具参考](https://github.com/koala73/worldmonitor/blob/main/docs/mcp-tools-reference.mdx)：查看工具用途、参数和数据更新时间说明。可用工具以 Lares 中加载的列表为准。
