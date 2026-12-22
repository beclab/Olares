---
outline: [2, 3]
description: 将 Global Situation Dashboard 接入 Lares，通过对话查询新闻和各地动态。
head:
  - - meta
    - name: keywords
      content: "Olares, Global Situation Dashboard, World Monitor, 新闻看板, Olares Router, Lares, MCP"
app_version: "1.0.3"
doc_version: "3.1"
doc_updated: "2026-12-18"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/global-situation-dashboard.md)为准。
:::

# 在 Lares 中使用 Global Situation Dashboard

Global Situation Dashboard 在交互式世界地图上汇集新闻、冲突、自然灾害、市场行情和基础设施动态。

在 Olares 上，Global Situation Dashboard 会在后台持续采集数据，默认通过 Olares Router 对新闻进行分类并生成简报。通过 MCP 接入 Lares 后，你可以在对话中查询某个地区的最新动态，并通过链接查看原始报道。

## 前提条件

- 一台运行 Olares 1.12.7 或更高版本的 AMD64 设备。
- 已在同一台 Olares 设备上安装 [Olares Router](./olares-router.md) 和 [Lares](lares.md#准备模型)，并为 Lares 准备好支持工具调用的模型。

## 将 Global Situation Dashboard 接入 Lares

首次安装 Global Situation Dashboard 时，系统会自动生成一把 MCP 密钥，连接 Lares 无需先创建自定义密钥。

1. 在 Market 搜索 Global Situation Dashboard，点击**获取**，然后点击**安装**，等待安装完成。
2. 从启动台打开 Global Situation Dashboard，点击右上角的 **MCP Setup**。窗口较窄时，可在设置齿轮旁找到插头图标。
3. 在 Lares 中进入 **Settings** > **MCP**，点击 **Add server**。在 **Server name** 中输入服务名称，例如 `gsd-dashboard`，然后在 **Transport** 中选择 **Streamable HTTP**。
4. 回到 **MCP Setup** 窗口，点击 **Copy URL**，将地址粘贴到 Lares 的 **MCP URL** 中。复制的地址已包含 `/api/mcp`。
5. 在 **MCP Setup** 窗口中点击 **Copy JSON**。在 Lares 的 **Headers** 中选中整个 `{}`，粘贴完整的 JSON。该 JSON 已包含 MCP 密钥。

   :::tip 提示
   如果粘贴后字段为空或仍显示旧内容，请在 **MCP Setup** 窗口中点击 **Paste not working? Open in a separate window**。从独立窗口逐项复制，每次粘贴后先在 Lares 中核对内容，再复制下一项。不要将 Headers JSON 发到对话中或放入共享文档。
   :::

6. 在 Lares 中点击 **Save**，确认该服务的工具列表中出现了 Global Situation Dashboard 的查询工具。

在 Lares 中新建对话，选择支持工具调用的模型，试着这样提问。

> 用 Global Situation Dashboard 帮我整理德国最近的新闻，附上原文链接。

确认 Lares 调用了 Global Situation Dashboard 的工具，再查看回答中的信息来源和时间。

:::details 可选：使用不同的 MCP 密钥
如需为多个智能体分别计算 MCP 调用额度，按照[编辑应用专属变量](../manual/olares/settings/manage-app-env.md#编辑应用专属变量)的步骤，打开 Global Situation Dashboard 的环境变量设置。在 `WORLDMONITOR_VALID_KEYS` 中填入以英文逗号分隔的密钥并保存，同时保留仍在使用的自定义密钥。

自定义密钥会替换自动生成的密钥，并启用 REST API 访问。**MCP Setup** 只显示第一把自定义密钥。如需使用其他密钥，只替换相应客户端 **Headers** 中 `X-WorldMonitor-Key` 的值。原来使用自动密钥的客户端也需要更新。
:::

## 常见问题

### Lares 能聊天，为什么看不到 Global Situation Dashboard 的工具调用？

检查 Lares 当前选择的模型是否支持工具调用。检查 MCP 服务的工具列表是否已加载。保存后新建对话，并在提问中说明要使用 Global Situation Dashboard。

### 为什么会看到登录页面或收到 401 响应？

看到登录页面通常说明填入的是 Global Situation Dashboard 网页或密钥窗口地址，而不是从 **MCP Setup** 复制的 **MCP URL**。请重新复制地址。收到 `401` 时，重新将完整的 **Headers JSON** 复制到 Lares。如果配置了自定义密钥，请确认客户端使用的密钥仍在 `WORLDMONITOR_VALID_KEYS` 中。

### 为什么面板或工具结果为空？

首轮数据采集可能需要一个多小时。在此期间，部分面板或工具的查询结果可能为空。关闭看板窗口后，数据采集仍会继续，你可以稍后再查看。

如果面板仍然没有数据，请检查相应的数据源是否需要 API 密钥。你可以在 Global Situation Dashboard 的[应用环境变量](../manual/olares/settings/manage-app-env.md#编辑应用专属变量)中添加该密钥。

## 了解更多

- [World Monitor MCP 工具参考](https://www.worldmonitor.app/docs/mcp-tools-reference)介绍了各工具的用途、参数和数据更新频率。可用工具以 Lares 中加载的列表为准。
