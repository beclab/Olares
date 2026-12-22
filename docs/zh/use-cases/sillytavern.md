---
outline: [2, 3]
description: SillyTavern 需要调用模型服务才能生成回复。你可以通过 Olares Router 使用默认对话模型，也可以直连提供商。
head:
  - - meta
    - name: keywords
      content: "Olares, SillyTavern, 聊天补全, OpenAI 兼容接口"
app_version: "1.0.13"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/sillytavern.md)为准。
:::

# 为 SillyTavern 接入对话模型

SillyTavern 需要调用模型服务才能生成回复。你可以通过 Olares Router 使用默认对话模型，也可以直连提供商。

## 获取 Router 地址

1. 在 Olares 1.12.7 或更高版本的应用市场安装 **SillyTavern**。如果直连提供商，请跳至下一节。如果使用 Router，请从启动台打开 Router。
2. 在 **Default models** 中确认 `default-chat` 显示为 **Callable**。如有需要，请先[选择默认对话模型](olares-router.md#选择系统默认名)。
3. <!--@include: ../reusables/ai-service-connections.md#router-openai-base-url-->

## 配置模型连接

1. 从启动台打开 SillyTavern，进入 API 连接面板，选择聊天补全。
2. 如果使用 Router，请将来源设为自定义 OpenAI 兼容服务，填入以 `/v1` 结尾的 Router 地址，API 密钥留空。选择或手动输入模型 ID `default-chat`。
3. 如果直连提供商，请将来源设为对应的提供商，填写该提供商的 API 密钥和模型 ID。
4. 连接后打开角色对话，发送一条消息。如果 Router 提示路径错误，请确认地址中只出现一次 `/v1`，并去掉末尾的 `/chat/completions`。

## 了解更多

- [在 SillyTavern 中配置自定义聊天补全接口](https://docs.sillytavern.app/usage/api-connections/openai/#custom-openai-compatible-endpoint)
