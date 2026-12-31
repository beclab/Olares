---
outline: [2, 3]
description: FastGPT 通过模型渠道转发请求。首次设置时，请至少配置一个语言模型和一个嵌入模型。
head:
  - - meta
    - name: keywords
      content: "Olares, FastGPT, AI Proxy, 嵌入模型, 模型渠道"
app_version: "1.0.19"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/fastgpt.md)为准。
:::

# 为 FastGPT 添加模型

FastGPT 通过模型渠道转发请求。首次设置时，请至少配置一个语言模型和一个嵌入模型。

## 登录并检查模型列表

1. 在 Olares 1.12.6 或更高版本的应用市场安装 FastGPT，按提示设置 `root` 的初始密码。
2. 从启动台打开 FastGPT，使用 `root` 登录，在管理后台的系统资源中打开系统模型页面。
3. 查找服务商支持的语言模型和嵌入模型。如果缺少某个模型，请在模型配置中添加名称、类型和服务商提供的准确模型 ID。

## 连接模型渠道

1. 添加模型渠道，选择提供商并填写 API 密钥。使用自定义接口时，填写服务商的基础地址。选中该密钥能调用的模型。
2. 保存并测试渠道。如果两个模型来自不同服务，请分别添加渠道。
3. 创建对话应用，选择语言模型，在预览区发送问题并查看回复。

## 了解更多

- [配置自托管 FastGPT 的模型和渠道](https://doc.fastgpt.io/self-host/config/model/intro)
- [创建对话应用](https://doc.fastgpt.io/guide/build/chat-agent)
