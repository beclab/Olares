---
outline: [2, 3]
title: 使用 Olares Router 作为你的 AI 网关
description: 通过 Olares Router 将 AI 应用连接到本地模型和云服务，选择模型名称，并根据应用运行位置获取地址和认证信息。
head:
  - - meta
    - name: keywords
      content: Olares, Router, AI 网关, OpenAI 兼容 API, 模型端点, API 密钥, 多模态
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/olares-router.md)为准。
:::

# 使用 Olares Router 作为你的 AI 网关

Olares Router 为应用提供统一入口，用于访问已接入 Olares 的本地模型和云服务。在 Router 中配置提供商后，兼容的应用即可调用其模型，无需在每个应用中重复填写提供商凭证。Router 适用于 Olares v1.12.7 及更高版本。

本指南介绍如何准备模型、选择模型名称，以及为运行在 Olares 内或电脑上的应用获取连接信息。

## 准备模型

从 Launchpad 打开 Router。管理提供商和配置模型需要管理员账号。

如果所需能力已有可用模型，继续[选择模型名称](#选择模型名称)。否则，先准备本地模型或接入云服务：

### 使用本地模型

1. 从 Market 安装模型应用。要自定义 LLM，请参见[通过 Engine Base 应用运行本地 LLM](llm-base-apps.md)。
2. 打开模型的 Model Console，等待 **Model** 显示为 **Ready**，且 **Engine** 显示为 **Running**。Router 会发现已安装模型应用提供的模型。

### 使用云端模型

1. 打开对应能力页面，例如 **LLM**，点击 **Manage providers** 并选择提供商。
2. 填写所需凭证和连接设置，保存提供商。
3. 添加要使用的该提供商模型。

提供商的 API 密钥填写在 Router 中。应用连接 Router 时，使用[下文](#从-router-获取连接信息)介绍的认证方式。

### 查找所需能力

Router 按能力将模型和服务分为四个页面：

| 页面 | 能力 | 示例 |
| --- | --- | --- |
| **LLM** | 聊天和响应 | 本地 Qwen 模型，以及 OpenAI、Anthropic、DeepSeek、Google Gemini 等提供商的模型 |
| **Audio** | 语音和音频处理 | 语音转文字、文字转语音、语音活动检测、说话人分离、对齐、音频增强和变声 |
| **Creative** | 图像、视频、音乐和 3D 生成 | 文生图、文生视频、音乐生成和 3D 生成 |
| **Tools** | AI 应用所需的辅助服务 | 嵌入、网页搜索、网页读取、重排序、OCR 和翻译 |

统一网关中的不同能力仍使用各自的请求格式。应用需要支持对应能力的 Router API。例如，仅配置聊天连接并不会同时完成网页搜索或语音合成的配置。

## 选择模型名称

如果希望应用跟随 Router 的默认选择，使用系统默认名。如果希望该应用始终调用某个指定模型，使用完整模型名称。

### 选择系统默认名

1. 打开 **Default models**，找到应用需要的能力。
2. 检查当前选中的模型或服务。要使用其他模型，修改该能力的选择。
3. 等待对应行显示为 **Callable**，然后在应用中填写该系统默认名。

常用系统默认名如下：

| 能力 | 名称 |
| --- | --- |
| 聊天 | `default-chat` |
| 嵌入 | `default-embedding` |
| 重排序 | `default-rerank` |
| 网页搜索 | `default-search` |
| 网页读取 | `default-scrape` |
| 语音合成 | `default-tts` |
| 语音转文字 | `default-stt` |

更换默认模型会影响使用该名称的应用。已填写完整模型名称的应用仍调用原先指定的模型。更换默认嵌入模型后，使用该默认模型的知识库需要为已有内容重新建立索引。

`default-search` 是 Router 的路由名称。只有应用通过 Router 的搜索接口调用时才能使用它。Open WebUI 和 Vane 的 SearXNG 配置仍填写 SearXNG 入口地址。

### 使用指定模型

1. 打开模型所属的能力页面，例如聊天模型所在的 **LLM** 页面，或嵌入模型所在的 **Tools** 页面。
2. 找到模型，点击 **View connection example**。
3. 在 **How to call this model** 窗口中复制包含提供商前缀的完整模型名称，填入应用的模型字段。

有关提供商前缀、别名和模型组的说明，请参见[模型命名规范](#理解模型命名规范)。

## 从 Router 获取连接信息

根据应用运行的位置选择以下步骤。安装在 Olares 内的应用和运行在电脑上的客户端可以使用同一个模型，但连接地址和认证要求有所不同。

### 连接 Olares 内的应用

如果应用已提供可用的 Router 连接，保留现有配置。需要手动配置时：

1. 打开 Router。<!--@include: ../reusables/ai-service-connections.md#router-openai-base-url-->

   这是 OpenAI 兼容应用使用的 Base URL。Claude Code 等 Anthropic 兼容应用会自行添加 `/v1/messages`，其 Base URL 使用你自己的 Router 域名，不包含 `/v1`：

   ```text
   https://router.laresprime.olares.com
   ```

2. 在应用的模型字段中填写上文选定的名称，例如 `default-chat` 或完整模型名称。
3. API 密钥可留空。应用要求此字段必填时，填写 `olares`。Olares 会向 Router 提供应用身份。
4. 保存应用中的连接配置，然后[检查连接](#检查连接)。

### 连接电脑上的应用

1. 在 Router 的对应能力页面找到模型，点击 **View connection example**。
2. 在 **How to call this model** 窗口中，根据所在网络选择连接方式：

   | 连接方式 | 使用方法 |
   | --- | --- |
   | **Devices in LAN** | 确保电脑和 Olares 位于同一局域网，复制与你的操作系统对应的 Base URL。 |
   | **Remote** | 在电脑上启用 [LarePass VPN](../manual/larepass/private-network.md#在-larepass-中启用专用网络)，然后复制远程 Base URL。 |

3. 在 **API keys** 页面为该客户端创建 Router API 密钥。
4. 在客户端中填写复制的 Base URL、上文选定的模型名称和 Router API 密钥。地址格式需要符合客户端要求。OpenAI 兼容客户端使用带 `/v1` 的 Base URL，Claude Code 使用不带 `/v1` 的 Router 地址。
5. 保存连接配置，然后[检查连接](#检查连接)。

局域网和远程客户端都需要 Router API 密钥。在浏览器中登录 Olares 或连接 LarePass VPN，并不会把登录身份传给独立运行的客户端。Olares 内应用使用的占位值 `olares` 不能用作外部客户端的 API 密钥。

完整的客户端配置示例请参见[在电脑上运行 OpenCode CLI](opencode.md#从你的计算机运行-opencode)。

## 检查连接

对于聊天模型，在应用中选择配置好的连接，发送一条简短消息。然后打开 Router 的 **Usage** 页面，根据请求时间和调用方找到对应记录，确认使用的是预期模型，且 **Status** 显示为 **Success**。

对于其他能力，在应用中执行对应操作，例如生成语音或为文档生成嵌入，然后在 **Usage** 中查看请求记录。

如果请求失败：

- 检查选定模型是否可用。本地模型尚未完成启动时，请参见[模型或引擎未就绪](../manual/help/ts-model-engine-not-ready.md)。
- 检查 Base URL 是否符合客户端的 API 格式和连接位置。
- 对于电脑上的客户端，检查 Router API 密钥和网络连接。局域网域名无法解析时，请参见[通过本地网络访问 Olares](../manual/get-started/local-access.md)。

## 什么是 Olares Router

Router 位于调用方与实际处理请求的模型或服务之间，负责鉴权、访问控制、配额管理和路由，并按调用方记录使用情况。

![Olares Router 架构](/images/manual/use-cases/router-archi2.png#bordered)

- 调用方包括 Olares 内的应用、携带 Olares 用户平台身份的请求，以及使用 Router API 密钥的外部客户端。
- Router 根据请求中的模型名称或路由选择后端。云服务提供商的凭证保存在 Router 中，无需分发给每个客户端。
- 后端执行实际任务。本地 LLM 和音频引擎由 Model Console 管理，FlowStudio 运行工作流，已安装的工具应用提供搜索等服务。云端模型由外部提供商运行。

### 调用方如何向 Router 鉴权

| 请求来源 | Router 如何识别调用方 | 调用方需要提供什么 |
| --- | --- | --- |
| 运行在 Olares 内的应用 | 平台提供应用身份 | 无需 Router API 密钥 |
| 携带已认证 Olares 用户平台身份的请求 | 平台提供用户身份 | 无需 Router API 密钥 |
| 电脑或其他外部设备上独立运行的客户端 | Router 验证 API 密钥，并将用量记在密钥所有者名下 | Router 签发的 API 密钥，通过 `Authorization: Bearer <api-key>` 发送 |

删除 Router API 密钥后，使用该密钥的访问随即终止。

## 理解模型命名规范

### 带斜杠的名字

Router 在第一个斜杠处拆分完整模型名称。斜杠前的部分标识提供商，后面的全部内容都是模型名称，包括其他斜杠和后缀。

| 示例 | 提供商 | 模型名称 |
| --- | --- | --- |
| `deepseek/deepseek-v4-flash` | `deepseek` | `deepseek-v4-flash` |
| `Olares/unsloth/Qwen3.5-27B-GGUF:Q4_K_M` | `Olares`，表示本地工作负载 | `unsloth/Qwen3.5-27B-GGUF:Q4_K_M` |

以上仅为命名示例。请从 Router 复制模型的完整名称，不要根据 Market 中的名称或 Hugging Face 仓库路径自行拼接。

### 不带斜杠的名字

不带斜杠的名称指向 Router 中配置的路由：

| 路由 | 用途 |
| --- | --- |
| 系统默认名 | `default-chat`、`default-tts` 等系统定义的名称，指向为该能力选定的模型 |
| 模型组 | 用一个名称调用一组模型，用于负载均衡 |
| 别名 | 为模型设置的自定义短名称 |

模型组或别名必须先在 Router 中配置，应用才能使用。一般接入场景使用系统默认名或复制完整模型名称即可。
