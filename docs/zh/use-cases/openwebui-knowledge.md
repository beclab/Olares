---
connectionVersion: "1.12.7"
connectionLatestPath: /zh/use-cases/openwebui-knowledge
outline: deep
description: 在 Olares 上通过 Open WebUI 上传文档并创建知识库，用于检索增强生成（RAG）。
head:
  - - meta
    - name: keywords
      content: Olares, Open WebUI, 知识库, RAG, 文档上传, PDF, 混合检索, 重排序
app_version: "1.0.56"
doc_version: "2.2"
doc_updated: "2026-12-21"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/openwebui-knowledge.md)为准。
:::

# 在 Open WebUI 中与文档和知识库聊天

<VersionRouteSelect />

Open WebUI 支持检索增强生成（RAG），可帮助本地 AI 模型基于你上传的文档或整理好的知识库回答问题。

本指南介绍如何在聊天会话中分析单个文档，以及如何构建可重复使用的持久知识集合。

## 学习目标

在本指南中，你将学习如何：

- 配置嵌入模型来处理文档文本。
- （可选）配置混合检索和重排序，筛选与问题相关的段落。
- 在聊天会话中上传并分析单个文档。
- 构建和管理持久知识库。
- （可选）为复杂文档版式配置高级内容提取引擎。

## 前提条件

开始前，确保已满足以下条件：

- 已安装并配置 [Open WebUI](openwebui.md)，且至少连接了一个本地模型。
- 拥有 Open WebUI 实例的管理员权限。
- 以下模型：

   | 模型类型 | 模型 | 获取方式 |
   | :--- | :--- | :--- |
   | Embedding | EmbeddingGemma | 从应用市场安装 |

## 配置嵌入模型

<!--@include: ../reusables/openwebui-embeddings.md#configure-embeddings-->

## （可选）配置检索和重排序 {#configure-retrieval-and-reranking}

混合检索结合关键词检索和向量检索来查找候选段落。重排序模型会根据段落与问题的相关性重新排序，再将选中的段落交给聊天模型。

1. 从应用市场安装一个重排序模型，例如 **BGE-Reranker-v2-m3**。如需使用其他模型，也可以[通过 Engine Base 部署](llm-base-apps.md)。
2. 打开 **Router** > **Default models**，将该模型设为默认重排序模型。等待 `default-rerank` 显示 **Callable**。
3. 在 Open WebUI 中，前往 **Admin Panel** > **Settings**，在 **Capabilities** 下选择 **Documents**。
4. 在 **Retrieval** 区域填写以下设置。这组配置从候选段落中保留重排序后排名最高的三个段落：

   | 字段 | 值 |
   | :--- | :--- |
   | **Full Text Threshold (Characters)** | `0`，使短文档也使用检索 |
   | **Always Use Full Text** | 关闭 |
   | **Hybrid Search** | 开启 |
   | **Reranking Engine** | **External** |
   | **API Base URL** | 将前面配置的 Router Base URL 末尾的 `/v1` 改为 `/v1/rerank`，例如 `https://router.laresprime.olares.com/v1/rerank` |
   | **API Key** | 留空。如果字段要求必填，填写 `olares` |
   | **Reranking Model** | `default-rerank` |
   | **Top K** | `10`，每次检索返回的候选段落数 |
   | **Top K Reranker** | `3`，重排序后保留的段落数 |

   将示例 URL 中的域名替换为你的 Router 域名，保留完整的 `/v1/rerank` 路径。其他检索选项保持默认值。

5. 点击 **Save**。启用混合检索或更换重排序模型无需重建文档索引。
6. 在聊天中附加文档或知识库后，保持附件的 **Full text** 选项关闭，以使用检索。你可以在 **Router** > **Usage** 中按 **Rerank** 筛选，查看调用的模型和请求状态。

## 分析单个文档

将文档直接附加到聊天会话中，用于一次性的分析和总结。

1. 开始一个新聊天。
2. 选择模型。
3. 点击聊天输入框下方的 <i class="material-symbols-outlined">add_2</i>，然后选择 **Upload Files**。

   ![Upload files in Open WebUI](/images/manual/use-cases/openwebui-upload-files1.png#bordered)

4. 上传 PDF 或文本文件。
5. 输入提示词，让模型分析文档。例如：

   ```plain
   Summarize the main points of this document.
   ```

6. 提交提示词。如果生成的回复包含文件引用，说明 Open WebUI 已成功将该文档加入上下文。

   ![File summary](/images/manual/use-cases/openwebui-file-summary1.png#bordered)

## 构建知识库

对于需要在多个聊天中重复使用的文档，需创建持久知识库。

1. 在 Open WebUI 中，点击你的头像图标，然后前往 **Workspace** > **Knowledge**。
2. 点击 **Create**。
3. 在 **What are you working on** 字段中，输入知识库名称。例如：`Product FAQs`。
4. 在 **What are you trying to achieve** 字段中，输入描述。例如：`Frequently asked questions and support guides for Olares products`。

   ![Create knowledge](/images/manual/use-cases/openwebui-create-knowledge1.png#bordered)

5. 点击 **Create Knowledge** 保存集合。
6. 点击 <i class="material-symbols-outlined">add</i> > **Upload files**，然后上传文件来填充知识库。

   ![Populate knowledge base](/images/manual/use-cases/openwebui-populate-knowledge1.png#bordered)

## 将知识库附加到聊天

创建知识库后，将其附加到聊天中，以便模型可以引用其内容。

1. 开始一个新聊天。
2. 选择模型。
3. 点击聊天输入框下方的 <i class="material-symbols-outlined">add_2</i>，然后选择 **Attach Knowledge**。
4. 选择要使用的知识集合。

   ![Attach knowledge base to chat](/images/manual/use-cases/openwebui-attach-knowledge-base1.png#bordered)

5. 询问与知识库内容相关的问题。模型会检索相关段落，并在回复中引用它们。

## （可选）配置高级提取引擎

默认情况下，Open WebUI 使用简单的文本提取引擎。对于包含表格或复杂格式的文档版式，需切换到 PaddleOCR，以获得更好的准确性。

:::warning 性能影响
PaddleOCR 需要更多 GPU VRAM，处理文档也比默认引擎更慢。仅在文档版式质量非常关键时使用该引擎。
:::

1. 从应用市场安装 PaddleOCR 应用。

   ![PaddleOCR installation](/images/manual/use-cases/paddleocr.png#bordered)

2. 获取 PaddleOCR 端点 URL：

   a. 打开 Olares 设置，然后前往**应用** > **PaddleOCR** > **入口**。

   b. 点击 **PaddleOCR**，然后复制端点 URL。例如：`https://17b4c78a.laresprime.olares.com`。

3. 在 Open WebUI 中，前往 **Admin Panel** > **Settings**。
4. 在左侧边栏中，找到 **Capabilities** 部分，然后选择 **Documents**。
5. 在 **Content Extraction** 区域中，按如下方式配置：

   a. **Content Extraction Engine**：在下拉列表中选择 **PaddleOCR-vl**。

   b. **API Base URL**：输入 PaddleOCR 端点 URL。

   c. **API Token**：输入任意文本，例如 `local`。不要留空。

   ![PaddleOCR config in Open WebUI](/images/manual/use-cases/openwebui-paddleocr-config1.png#bordered)

6. 点击 **Save**。
