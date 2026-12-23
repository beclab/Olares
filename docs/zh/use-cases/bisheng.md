---
outline: [2, 3]
description: BISHENG 使用你在应用设置中配置的模型服务。当前 Olares 安装包已移除 Ollama 依赖，升级后请检查原有的模型配置。
head:
  - - meta
    - name: keywords
      content: "Olares, BISHENG, 大语言模型, 模型管理"
app_version: "1.0.16"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/bisheng.md)为准。
:::

# 在 BISHENG 中添加模型提供商

BISHENG 使用你在应用设置中配置的模型服务。当前 Olares 安装包已移除 Ollama 依赖，升级后请检查原有的模型配置。

## 打开模型管理页面

1. 在 Olares 1.12.6 或更高版本的应用市场安装 **BISHENG**，从启动台打开应用。
2. 首次安装时，第一个注册的账号会成为系统管理员。如果已完成初始化，请使用管理员账号登录。
3. 在 BISHENG 设置中打开模型管理页面，先检查列表中是否已有要使用的提供商。

## 配置并测试对话模型

1. 添加或编辑提供商。使用 OpenAI 等云服务时，填写连接名称和提供商的 API 密钥。使用已有的 Ollama 服务时，选择 **Ollama**，填写 BISHENG 能访问的服务地址。
2. 使用该服务提供的模型 ID 添加大语言模型，保存配置，确认模型出现在提供商的列表中。
3. 在 BISHENG 助手中选择该模型，在预览区发送一个简短问题。如果服务由另一个应用提供，请确认地址指向该服务。`localhost` 指的是 BISHENG 自身的运行环境。

## 了解更多

- [查看 BISHENG 2.4 的初始化和管理员注册说明](https://github.com/dataelement/bisheng/tree/v2.4.0#quick-start)
