---
outline: [2, 3]
description: 在 Olares 上为 LangBot 配置模型服务和 Telegram 机器人，通过轮询接收消息，完成第一次私聊。
head:
  - - meta
    - name: keywords
      content: "Olares, LangBot, Telegram, 对话模型, 机器人令牌"
app_version: "1.0.15"
doc_version: "2.0"
doc_updated: "2026-12-30"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/langbot.md)为准。
:::

# 用 LangBot 连接 Telegram 机器人

LangBot 通过轮询接收 Telegram 消息。只要 Olares 设备能访问 Telegram 和模型服务，就可以保留 LangBot 的内部入口，无需开放公网回调地址。

安装 LangBot 需要 Olares 1.12.7 或更高版本。

:::warning 从 LangBot 3.x 升级
升级前，请备份数据并预留一份副本的空间。升级会保留原有文件，但你需要重新设置账号、机器人连接、模型和流水线。如果使用了插件，还需重新安装和配置插件。
:::

## 连接模型服务

1. 在应用市场安装 **LangBot**。从启动台打开 LangBot，注册或登录账号，按提示选择工作区。如果出现设置向导，点击**跳过**，按以下步骤配置。
2. 在 LangBot 侧栏底部点击**模型配置**，再点击**添加供应商**。填写供应商名称，选择类型，填入模型服务商提供的请求 URL 和 API Key，保存配置。
3. 在供应商卡片上点击**添加模型**，选择**对话**。在**模型名称**中填写该 API Key 有权调用的模型 ID，保存模型。
4. 打开**流水线**，选择默认流水线。检查主模型是否为刚添加的模型。如果不是，选择该模型并保存。打开**对话调试**，发送一个简短的问题，确认收到回复后再连接 Telegram。

## 连接 Telegram 并测试回复

1. 在 Telegram 中打开 [BotFather](https://t.me/BotFather)，发送 `/newbot`，设置机器人名称和以 `bot` 结尾的用户名。复制并妥善保管 BotFather 返回的机器人令牌。
2. 在 LangBot 中打开**机器人**，创建机器人。填写名称，在**绑定流水线**中选择刚测试过的流水线，将适配器设为**电报**（Telegram）。
3. 将 BotFather 返回的令牌粘贴到**令牌**中，点击**提交**，确认机器人已启用。
4. 在 Telegram 中打开与机器人的私聊，点击 **Start**，发送一个问题，确认机器人在当前对话中回复。

如果**对话调试**能收到回复，但 Telegram 没有回复，请检查机器人令牌和所选流水线，并确保只有一个运行中的实例使用该令牌轮询 Telegram。

## 了解更多

- [创建 Telegram 机器人并获取令牌](https://core.telegram.org/bots/tutorial#obtain-your-bot-token)
