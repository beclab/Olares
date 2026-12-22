---
outline: [2, 3]
description: Agent Zero 使用对话模型回复消息，使用辅助模型处理摘要等后台任务。两者可以使用同一个提供商。
head:
  - - meta
    - name: keywords
      content: "Olares, Agent Zero, 对话模型, 辅助模型, TensorZero"
app_version: "1.0.13"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/agent-zero.md)为准。
:::

# 为 Agent Zero 接入对话模型

Agent Zero 使用对话模型回复消息，使用辅助模型处理摘要等后台任务。两者可以使用同一个提供商。

## 配置模型提供商

1. 在 Olares 1.12.6 或更高版本的应用市场安装 **Agent Zero**，从启动台打开应用，进入 **Settings**。
2. 使用云服务时，在 **API Keys** 中填写提供商的 API 密钥。在 **Agent Settings** > **Chat Model** 中选择该提供商，输入账号可调用的完整模型 ID。
3. 如果使用自己的 OpenAI 兼容服务，请改选 **Other OpenAI compatible**，填写该服务的模型名称、API 基础地址和密钥。如果已部署 TensorZero，请参照 [AgentZero 示例](tensorzero.md#将模型路由到客户端应用)填写网关对应的模型名称和路径。

## 检查模型设置

1. 在 **Utility Model** 中选择处理后台任务的提供商和模型，然后保存设置。
2. 新建对话并发送一个简短问题。如果出现 `Invalid model ID`，请对照所选提供商的模型列表检查 ID，包括可能需要的提供商前缀。

## 了解更多

- [配置 Agent Zero 的对话模型和辅助模型](https://github.com/agent0ai/agent-zero/blob/v0.9.8.2/docs/setup/installation.md#chat-model-settings)
- [获取 Olares Router 连接信息](olares-router.md#连接-olares-内的应用)
