---
outline: [2, 3]
title: 在 OpenClaw 中启用网页搜索
description: 将 OpenClaw 连接到 Olares 上的 SearXNG，搜索最新信息并在对话中核对来源。
head:
  - - meta
    - name: keywords
      content: Olares, OpenClaw, 网页搜索, SearXNG, web_search, web_fetch
app_version: "3.0.5"
doc_version: "1.0"
doc_updated: "2026-12-31"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/openclaw-web-access.md)为准。
:::

# 在 OpenClaw 中启用网页搜索

启用网页搜索后，OpenClaw 可以查找最新信息，并在回复中附上来源链接。本文使用 SearXNG，这项搜索服务可以在 Olares 上运行，无需 API 密钥。

## 学习目标

- 将 OpenClaw 连接到 SearXNG，启用网页搜索。
- 确认 OpenClaw 使用了网页搜索，并核对信息来源。

## 前提条件

- Olares 1.12.8 或更高版本。
- 已安装 [OpenClaw](openclaw.md#安装-openclaw)，并能使用支持工具调用的模型[在浏览器中对话](openclaw.md#与-openclaw-对话)。

## 获取 SearXNG 端点地址

OpenClaw 需要通过端点地址连接 Olares 设备上的 SearXNG。如果已经安装了 SearXNG，可以跳过第 1 步。

1. 以管理员身份打开应用市场，搜索“SearXNG”，点击**获取**，再点击**安装**，等待安装完成。
2. 打开 Olares 设置，进入**应用** > **SearXNG** > **入口** > **SearXNG**，复制 **Endpoint** 下的 HTTPS 地址。

## 将 OpenClaw 连接到 SearXNG

在 OpenClaw 配置向导中选择 SearXNG 作为搜索服务，并填入刚才复制的地址。

1. 从启动台打开 **OpenClaw CLI (SSH)**。
2. 运行以下命令配置网页工具。

   ```bash
   openclaw configure --section web
   ```

3. 按下表完成设置。每次选择或输入后，按回车确认。

   | 提示 | 操作 |
   | :--- | :--- |
   | **Enable the web_search tool?** | 选择 **Yes**。 |
   | **Search provider** | 输入 `searx`，找到并选择 **SearXNG Search**。 |
   | **SearXNG Base URL** | 粘贴刚才复制的端点地址。 |
   | **Install SearXNG plugin?** | 选择 **Download from npm (@openclaw/searxng-plugin)**，等待出现 **Installed SearXNG plugin**。 |
   | **Enable the web_fetch tool?** | 选择 **Yes**，允许 OpenClaw 直接读取指定网页。 |

## 验证网页搜索

OpenClaw 即使不通过 SearXNG 也能直接读取网页。要确认搜索服务已接通，需要查看 OpenClaw 实际调用了哪个工具。

1. 从启动台打开 **OpenClaw**，点击 **New session**。
2. 让 OpenClaw 搜索网页，并附上来源链接。例如：

   ```text
   帮我上网查一下 Firefox 桌面版最新的稳定版本。
   版本号是多少？什么时候发布的？请附上 Mozilla 的发行说明链接。
   ```

3. 在对话中确认 OpenClaw 调用了 `web_search`，再打开链接核对版本号和发布日期。
