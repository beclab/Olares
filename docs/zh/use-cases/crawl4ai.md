---
outline: [2, 3]
description: Crawl4AI 的 Playground 可以直接提取网页正文。基础 Markdown 提取无需安装 Ollama 或填写模型 API 密钥。
head:
  - - meta
    - name: keywords
      content: "Olares, Crawl4AI, Playground, Markdown, 网页提取"
app_version: "1.0.9"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/crawl4ai.md)为准。
:::

# 用 Crawl4AI 将网页转换为 Markdown

Crawl4AI 的 Playground 可以直接提取网页正文。基础 Markdown 提取无需安装 Ollama 或填写模型 API 密钥。

## 打开 Playground

1. 在 Olares 1.12.6 或更高版本的应用市场安装 **Crawl4AI**，从启动台打开 Crawl4AI。
2. 打开 **Playground**。如果首页显示 API 信息，在同一域名下打开 `/playground`。

## 检查提取结果

1. 将网页地址设为 `https://example.com/`，保留默认浏览器和抓取设置，开始抓取。
2. 打开 Markdown 结果，查找 `Example Domain`。如果请求失败，请检查 Olares 能否访问目标网页。

此版本通过 Olares 入口控制访问。Olares 上的 Crawl4AI 0.8.9 已关闭应用内 API 令牌校验，请保留[入口访问限制](../manual/olares/settings/manage-entrance.md)。

## 了解更多

- [在 Crawl4AI Playground 中配置抓取任务](https://docs.crawl4ai.com/core/self-hosting/#playground-interface)
