---
outline: [2, 3]
description: 在 Olares 设置中为 LibreChat 添加兼容 OpenAI 的模型端点，指定模型 ID 并开始对话。
head:
  - - meta
    - name: keywords
      content: "Olares, LibreChat, 模型端点, 对话模型"
app_version: "1.0.14"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/librechat.md)为准。
:::

# 为 LibreChat 接入对话模型

通过 Olares 应用设置，可以为 LibreChat 额外添加一个兼容 OpenAI 的端点。你可以连接 Olares 上已运行的模型服务，也可以使用外部提供商。

## 配置模型端点

1. 在 Olares 1.12.7 或更高版本的应用市场安装 **LibreChat**，从启动台打开应用并注册 LibreChat 账号。
2. 使用 Olares 上的模型应用时，从模型应用中复制模型 ID，再到**设置** > **应用**中选择该模型应用，复制 API 入口的**端点**。使用外部服务时，从提供商处获取 API 基础地址、模型 ID 和密钥。
3. 在 Olares 设置中打开 [LibreChat 的环境变量](../manual/olares/settings/manage-app-env.md)，填写以下参数。

   | 变量 | 填写内容 |
   |:---|:---|
   | `ENDPOINT_NAME` | 模型选择器中显示的名称，例如 `My models` |
   | `ENDPOINT_BASE_URL` | API 基础地址。如果地址末尾没有 `/v1`，应用会自动补上。无需填写 `/chat/completions`。 |
   | `ENDPOINT_MODELS` | 模型 ID，多个 ID 用英文逗号分隔。如果服务支持通过 `/v1/models` 获取列表，可以留空。 |
   | `ENDPOINT_API_KEY` | 模型服务的 API 密钥。仅在服务允许免密调用时留空。 |

## 开始对话

1. 保存设置，等待 LibreChat 重启。
2. 新建对话，选择刚配置的端点和模型，发送一个问题，确认能收到回复。

如果看不到新端点，请检查 `ENDPOINT_BASE_URL`。该变量为空时，应用会隐藏这个端点。

## 了解更多

- [在 LibreChat 中选择和切换模型](https://www.librechat.ai/docs/user_guides/models#pick-a-model)
- [查看 LibreChat 自定义端点参数](https://www.librechat.ai/docs/configuration/librechat_yaml/object_structure/custom_endpoint)
- [将 Context7 接入 LibreChat](context7.md#librechat)
