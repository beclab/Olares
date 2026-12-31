---
connectionVersion: "1.12.7"
connectionLatestPath: /zh/use-cases/dify
outline: [2, 3]
description: 在 Olares 上通过 Router 接入本地对话模型，将文档导入 Dify 知识库，创建聊天助手并验证回答。
head:
  - - meta
    - name: keywords
      content: "Olares, Dify, 聊天助手, 知识库, 本地模型, Router"
app_version: "1.1.18"
doc_version: "2.0"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/dify.md)为准。
:::

# 用 Dify 搭建文档问答助手

<VersionRouteSelect />

Dify 可以从知识库中检索相关段落，再交给对话模型生成回答。本教程以查询工作坊取件码为例，带你用一份文本文件验证整个流程。

## 学习目标

- 通过 Router 将 Dify 连接到 Olares 上的本地对话模型。
- 创建知识库，让聊天助手根据上传的文件回答问题。

<!-- #region dify-workspace -->
## 安装并登录 Dify

:::warning 先导出旧版数据
如果你还在使用 Olares 1.12.6 之前的旧版 Dify，请在卸载前按照[迁移指南](dify-upgrade.md)导出每位用户的应用配置和知识库原始文件。新版无法直接复用旧索引。
:::

1. 请 Olares 管理员在应用市场安装 [Dify](https://www.olares.com/market/app/market.olares/difyv3)。Dify 是[共享应用](../manual/olares/market/shared-apps.md)，只需安装一次。
2. 从启动台打开 Dify。首次设置时，按提示创建工作空间所有者账号。如果已有工作空间，请让所有者邀请你，再用受邀账号登录。
<!-- #endregion dify-workspace -->

## 连接本地对话模型

### 获取 Router 连接信息

先在应用市场安装适合你设备的本地对话模型，等待模型运行。如果已有可用的模型，可以直接使用。

1. 从启动台打开 Router，在 **Default models** 中检查 `default-chat` 指向的模型。如果需要更改，请让管理员[选择本地对话模型](olares-router.md#选择系统默认名)。更改会影响所有使用 `default-chat` 的应用。等待状态变为 **Callable**。
2. <!--@include: ../reusables/ai-service-connections.md#router-openai-base-url-->

### 在 Dify 中添加模型

请 Dify 工作空间所有者或管理员完成以下配置。如果工作空间已有可用的本地对话模型，可以直接创建知识库。

1. 打开**集成** > **模型供应商**。如果尚未安装 [OpenAI-API-compatible](https://marketplace.dify.ai/plugin/langgenius/openai_api_compatible) 插件，先从 Dify 插件市场安装。
2. 在 **OpenAI-API-compatible** 下点击**添加模型**，按下表填写并保存。

   | 字段 | 设置 |
   | --- | --- |
   | 模型类型 | `LLM` |
   | 模型名称 | `default-chat` |
   | API Base URL | 上一步获取的 Router 地址，以 `/v1` 结尾。 |
   | API Key | Olares 内的应用使用平台身份，留空即可。如果插件要求必填，输入 `olares`。 |
   | 对话类型 | **对话** |
   | 模型上下文长度 | 不超过[模型支持的上下文长度](olares-router.md#查看上下文长度)。 |

<!-- #region dify-chatbot -->
## 导入测试文件

1. 在电脑上创建文本文件 `pickup.txt`，写入以下内容并保存。

   `海港工作坊的取件码是 MAPLE-42。`

   如果使用 Olares 文件管理器中的文档，请先[下载到电脑](../manual/olares/files/add-edit-download.md#下载文件)。Dify 导入的是文件副本，原文件更新后需要重新导入。
2. 在 Dify 中打开**知识库** > **创建** > **创建即用型知识库**。
3. 选择**导入已有文本**，上传 `pickup.txt`，点击**下一步**。
4. 分段模式选择**通用**，索引方式选择**经济**。这种方式按关键词检索，无需配置嵌入模型。
5. 点击**保存并处理**。等待索引完成，记下知识库名称。

## 创建并测试聊天助手

1. 打开**工作室** > **创建空白应用**。展开**新手适用**，选择**聊天助手**，输入名称 `工作坊问答`，点击**创建**。
2. 在**调试与预览**中选择刚才配置的对话模型。
3. 在编辑区的**知识库**旁点击**添加**，选择刚才创建的知识库并确认。
4. 在**提示词**中输入 `只根据知识库内容回答。如果找不到答案，请说“文档中没有相关信息”。`
5. 在**调试与预览**中提问 `海港工作坊的取件码是什么？`，检查回答中是否包含 `MAPLE-42`。

如果回答中没有取件码，请在知识库中用同一个问题[测试检索](https://docs.dify.ai/zh/self-host/use-dify/knowledge/test-retrieval)。如果能检索到取件码，请检查助手是否关联了正确的知识库。验证通过后，你可以点击**发布**。

## 了解更多

- [在 Dify 中配置模型供应商](https://docs.dify.ai/zh/self-host/use-dify/workspace/model-providers)
- [选择知识库索引方式](https://docs.dify.ai/zh/self-host/use-dify/knowledge/create-knowledge/setting-indexing-methods)
- [在 Dify 中配置聊天助手](https://docs.dify.ai/zh/self-host/use-dify/build/chatbot)
<!-- #endregion dify-chatbot -->
