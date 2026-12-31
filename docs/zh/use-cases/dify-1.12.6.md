---
connectionVersion: "1.12.6"
connectionLatestPath: /zh/use-cases/dify
noindex: true
search: false
outline: [2, 3]
description: 在 Olares 上通过模型控制台接入本地对话模型，将文档导入 Dify 知识库，创建聊天助手并验证回答。
head:
  - - meta
    - name: keywords
      content: "Olares, Dify, 聊天助手, 知识库, 本地模型, 模型控制台"
app_version: "1.1.18"
doc_version: "2.0"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/dify-1.12.6.md)为准。
:::

# 在 Olares 1.12.6 上用 Dify 搭建文档问答助手

<VersionRouteSelect />

Dify 可以从知识库中检索相关段落，再交给对话模型生成回答。本教程以查询工作坊取件码为例，带你用一份文本文件验证整个流程。

## 学习目标

- 使用模型控制台提供的连接信息，将 Dify 连接到 Olares 上的本地对话模型。
- 创建知识库，让聊天助手根据上传的文件回答问题。

<!--@include: ./dify.md#dify-workspace-->

## 连接本地对话模型

### 从模型控制台获取连接信息

在应用市场安装一个带有模型控制台的本地对话模型，或使用已安装的模型。

<!--@include: ../reusables/ai-service-connections-1.12.6.md#get-model-connection-details-->

### 在 Dify 中添加模型

请 Dify 工作空间所有者或管理员完成以下配置。如果工作空间已有可用的本地对话模型，可以直接创建知识库。

1. 打开**集成** > **模型供应商**。如果尚未安装 [OpenAI-API-compatible](https://marketplace.dify.ai/plugin/langgenius/openai_api_compatible) 插件，先从 Dify 插件市场安装。
2. 在 **OpenAI-API-compatible** 下点击**添加模型**，按下表填写并保存。

   | 字段 | 设置 |
   | --- | --- |
   | 模型类型 | `LLM` |
   | 模型名称 | 从模型控制台复制的模型名称。 |
   | API Base URL | 从模型控制台复制的 Base URL，无需追加路径。 |
   | API Key | 留空。 |
   | 对话类型 | **对话** |
   | 模型上下文长度 | 不超过模型支持的上下文长度。 |

<!--@include: ./dify.md#dify-chatbot-->
