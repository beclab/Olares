---
outline: [2, 3]
description: Novel 是支持 AI 续写的网页编辑器。连接模型前也可以编写文字和调整格式。
head:
  - - meta
    - name: keywords
      content: "Olares, Novel, 编辑器, OpenAI, 自动补全"
app_version: "1.0.14"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/novel.md)为准。
:::

# 用 Novel 起草文稿

Novel 是支持 AI 续写的网页编辑器。连接模型前也可以编写文字和调整格式。

## 开始写作

1. 在 Olares 1.12.6 或更高版本的应用市场安装 Novel，从启动台打开应用。
2. 输入标题和正文，在新行输入 `/` 选择内容块类型。清理浏览器数据前，请将重要草稿另存为文件。

## 启用 AI 续写

1. 在 [Olares 环境变量设置](../manual/manage-system-env.md)中填写 OpenAI 密钥，或设置自定义 OpenAI 兼容服务的地址和配套密钥。
2. 设置生效后重新打开 Novel，尝试续写一句话。如果两种密钥都已配置，Novel 优先使用自定义密钥。切回 OpenAI 时，请清空自定义服务地址和密钥。

## 了解更多

- [了解 Novel 编辑器和 AI 功能](https://github.com/steven-tey/novel)
