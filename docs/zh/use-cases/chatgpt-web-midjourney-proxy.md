---
outline: [2, 3]
description: ChatGPT Web Midjourney Proxy 提供对话和绘图界面。使用哪个服务，就需要自行准备该服务的 API 凭据和可用额度。
head:
  - - meta
    - name: keywords
      content: "Olares, ChatGPT Web Midjourney Proxy, OpenAI 接口, Midjourney 代理"
app_version: "1.0.19"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/chatgpt-web-midjourney-proxy.md)为准。
:::

# 为 ChatGPT Web Midjourney Proxy 配置服务

ChatGPT Web Midjourney Proxy 提供对话和绘图界面。使用哪个服务，就需要自行准备该服务的 API 凭据和可用额度。

## 接入对话服务

1. 在 Olares 1.12.6 或更高版本的应用市场安装 **ChatGPT Web Midjourney Proxy**。从启动台打开应用，进入连接设置。
2. 使用 OpenAI 时，保留 **OpenAI接口地址** 的默认值 `https://api.openai.com`，将占位密钥替换为自己的 OpenAI API 密钥。使用其他兼容服务时，填写该服务的地址和配套密钥。
3. 保存设置，选择账号有权调用的模型，发送一条简短消息并查看回复。

## 按需接入绘图服务

1. 从已部署的 Midjourney Proxy 服务获取地址和 API 密钥。预填的 `your-mj-server` 是占位地址。
2. 在 Midjourney 设置中填写该地址和密钥，保存后可提交一条测试提示词。请求可能消耗额度。

## 了解更多

- [查看项目的自定义 API 地址和密钥设置](https://github.com/Dooy/chatgpt-web-midjourney-proxy#自定义服务端api-keybase_url)
