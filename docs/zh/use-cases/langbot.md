---
outline: [2, 3]
description: 在 Olares 上为 LangBot 配置模型服务和 Telegram 机器人，通过轮询接收消息，完成第一次私聊。
head:
  - - meta
    - name: keywords
      content: "Olares, LangBot, Telegram, 对话模型, 机器人令牌"
app_version: "1.0.9"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/langbot.md)为准。
:::

# 用 LangBot 连接 Telegram 机器人

LangBot 可以用对话模型回复 Telegram 消息。LangBot 3.4.13 的 Telegram 适配器会主动轮询新消息。只要 Olares 能访问 Telegram 和模型服务，就可以保留 LangBot 的内部管理入口，无需开放公网回调地址。

## 连接模型服务

1. 在 Olares 1.12.6 或更高版本的应用市场安装 **LangBot**。从启动台打开应用，设置管理员邮箱和密码。
2. 登录后打开**设置**，在模型服务配置中填写提供商的 API 密钥，以及该密钥有权调用的模型 ID。例如，使用 OpenAI 对话模型时，在 `keys` 的 OpenAI 项中填写密钥，在 `model` 中填写提供商给出的模型 ID。保存配置。

## 连接 Telegram 并测试回复

1. [通过 BotFather 创建 Telegram 机器人](https://core.telegram.org/bots/tutorial#obtain-your-bot-token)，复制机器人令牌。请将它与模型 API 密钥分开保管。
2. 在消息平台配置的 `platform-adapters` 中找到 `telegram`，将机器人令牌填入 `token`，开启 `enable`。保存后重启 LangBot，让配置生效。
3. 在 Telegram 中打开与机器人的私聊，点击 **Start**，发送一个简短的问题。

如果没有收到回复，请查看 LangBot 日志，检查 Telegram 连接或模型调用是否出错。确保只有一个运行中的机器人实例使用该令牌轮询消息。

## 了解更多

- [排查 LangBot 收发 Telegram 消息时遇到的问题](https://langbot.app/docs/zh/usage/platforms/telegram/#排查问题)
