---
outline: [2, 3]
title: 使用 Olares Router 作为你的 AI 网关
description: 在 Olares Router 中管理 AI 模型、创建 API 密钥、连接应用，并调整本地模型的上下文、引擎启动参数和推理强度。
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

通过 Router，你可以选择默认模型、连接应用、创建 API 密钥，以及调整本地模型的启动参数和推理设置。

## 准备模型

从 Launchpad 打开 Router。管理提供商和配置模型需要管理员账号。

如果所需能力已有可用模型，继续[选择模型名称](#选择模型名称)。否则，先准备本地模型或接入云服务：

### 使用本地模型

1. 从 Market 安装模型应用。要自定义 LLM，请参见[通过 Engine Base 应用运行本地 LLM](llm-base-apps.md)。
2. 打开模型的 Model Console，等待 **Model** 显示为 **Ready**，且 **Engine** 显示为 **Running**。Router 会发现已安装模型应用提供的模型。

### 使用云端模型

1. 打开对应能力页面，例如 **LLM**，点击 **Manage providers** 并选择提供商。
2. 填写 **Provider name**，以及该提供商要求的凭证和连接设置，然后点击 **Add**。
3. 在提供商的模型列表中，从 **Available** 找到所需模型，点击 **Add this model**。对于从自身端点发现模型的提供商，使用 **Fetch models**。
4. 返回能力页面，确认已添加的模型出现在列表中。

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

### 测试网页读取服务 {#test-page-reader}

搜索服务用于查找链接，网页读取服务用于获取指定网址的正文。在 Router 2.8.0 或更高版本中，可以先测试网页读取效果，再连接应用。

1. 打开 **Tools** > **Manage providers**，选择 Firecrawl、Crawl4AI 或 Jina。
2. 如果使用本地服务，前往 Olares **设置** > **应用** > **[应用名称]** > **入口**，复制服务端点。在 Router 中填写端点和服务商要求的凭据。
3. 在网址测试中输入要读取的公开页面地址，例如 `https://example.com/`。运行测试，查看响应耗时和提取的字符数。如果字符数为零或测试失败，请检查错误详情，并换一个公开页面重试，排除目标网站的问题。
4. 启用该服务。如果应用使用 `default-scrape`，请在 **Default models** 中确认该路由显示 **Callable**。

## 选择模型名称

如果希望应用跟随 Router 的默认选择，使用系统默认名。如果希望该应用始终调用某个指定模型，使用完整模型名称。

### 选择系统默认名

1. 打开 **Default models**，找到应用需要的能力。
2. 检查当前选中的模型或服务。要修改，点击该行的 **Edit route**，选择 **Target model**，然后点击 **Save**。如果希望 Router 自动选择可用的兼容模型，保留 **Automatic**。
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

例如，`Olares/unsloth/Qwen3.5-27B-GGUF:Q4_K_M` 是完整模型名称。请从 Router 复制你所用模型的名称，不要填写 Market 中的显示名称或 Hugging Face 仓库路径。

## 创建 API 密钥

电脑或其他外部设备上的客户端需要 Router API 密钥。运行在 Olares 内的应用使用平台身份，无需创建密钥。

1. 打开 **API keys**，点击 **Create a key**。
2. 填写密钥设置：

   | 字段 | 填写方式 |
   | --- | --- |
   | **Key name** | 填写能识别客户端的名称，例如 `OpenCode on my laptop` |
   | **Owner** | 为自己的客户端创建密钥时，保留当前账号 |
   | **Available models** | 保留 **All models**，或选择客户端所需的模型或路由。客户端使用 `default-chat` 时，将该路由包含在内 |
   | **Expiration** | 选择有效期。不设置到期时间时，选择 **Never** |
   | **Quota limits (optional)** | 按需设置用量限制，也可以留空 |

3. 点击 **Create**。
4. 在 **API key created** 窗口中点击 **Copy**，关闭窗口前保存完整密钥。Router 只会显示一次完整密钥。
5. [配置客户端连接](#连接电脑上的应用)时，将该密钥填入客户端的 API 密钥字段。

后续需要修改名称、模型访问范围或有效期时，点击密钥所在行的 **Edit**。需要停止该密钥的访问时，使用 **Revoke**。正在使用它的客户端需要换用新密钥才能重新连接。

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

3. 为客户端[创建 Router API 密钥](#创建-api-密钥)，或使用允许访问所选模型或路由的现有密钥。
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


## 配置本地模型

在 Router 中打开本地模型的 **Model card**，可以修改引擎参数、能力声明和采样参数。这些设置会影响所有调用该模型的应用。修改 `default-chat` 只会切换所选模型，不会改变模型本身的配置。

编辑模型卡片前，模型应用必须处于运行状态。如果 Router 显示 **App is paused**，从 **Market** > **My Olares** 恢复应用，等待 Model Console 显示 **Model: Ready** 和 **Engine: Running**。

### 查看上下文长度

<!--@include: ../reusables/ai-service-connections.md#model-context-window-->

### 修改引擎启动参数

修改 **Engine args** 会重启推理引擎，期间模型暂时无法使用。保存前，先等待正在进行的请求结束。

1. 在 **LLM** 页面找到本地模型，点击信息图标，打开 **Model card**。
2. 点击 **Edit**，在 **Engine args** 中修改已有的对应参数，保留其他参数。例如：

   | 要修改的设置 | 引擎 | 示例 |
   | --- | --- | --- |
   | 上下文长度 | llama.cpp | 将现有 `-c` 的值改为 `-c 65536`，设置 65,536 token 的上下文预算 |
   | 并发请求数 | llama.cpp | 将现有 `-np` 的值改为 `-np 1`，每次处理一个请求 |
   | GPU 显存使用比例 | vLLM | 设置 `--gpu-memory-utilization 0.9`，最多使用引擎可见 GPU 显存的 90% |

   以上仅为示例，不是所有模型都应使用的配置。更长的上下文和更多并发请求需要更多内存。其他引擎的可用选项请参见[引擎参数参考](llm-base-apps.md#引擎调优参数)。

3. 点击 **Save**。打开模型的 Model Console，等待 **Engine** 恢复为 **Running**。如果 Router 提示需要重启应用，按提示重启模型应用。
4. 重新打开 **Model card**，检查保存的参数和上下文。修改上下文长度后，将客户端的上下文设置同步设为模型的单请求上限或更小，再发送一条简短请求。

只需重启推理引擎、不修改参数时，在 **Model card** 中点击 **Restart engine**，等待恢复为 **Running**。

实例预留的最小 GPU 显存另在[模型应用的环境变量设置](llm-base-apps.md#调整实例的-gpu-显存需求)中配置。Basalt 的上下文和 KV 缓存设置请按 [Basalt 环境变量步骤](llm-base-apps.md#修改上下文长度或引擎显存比例)调整。

### 配置推理强度（thinking effort）

对于支持选择推理档位的模型，在模型卡片中配置 `reasoning_effort`，兼容的客户端就可以提供相应选项。可用值取决于模型和引擎。勾选能力声明不会让原本不支持该能力的模型获得这项功能。

1. 打开模型的 **Model card**，点击 **Edit**。
2. 在 **Capabilities** 中启用 **reasoning_effort**。
3. 在 **Sampling parameters** 中找到 `reasoning_effort`。已有该参数时，编辑现有行。没有时，点击 **Add parameter**。
4. 设置参数类型、默认值和支持的选项。例如，Glimmer 1.5 NVFP4 (Basalt)使用以下值：

   | 字段 | 示例值 |
   | --- | --- |
   | **Name** | `reasoning_effort` |
   | **Type** | `string` |
   | **Default** | `low` |
   | **Min** / **Max** | 留空 |
   | **Options** | `low,medium,high,xhigh` |

   要将默认值改为 `medium`，修改 **Default**，并确保 **Options** 包含 `medium`。请使用当前模型支持的值，不要将这组示例直接用于所有模型。

5. 点击 **Save**，重新打开模型卡片，在 **Tunable parameters** 中检查 `reasoning_effort`。
6. 在 Lares 中新建对话，选择该模型，再从模型选择器旁的推理菜单中选择 **Low** 等档位。其他客户端使用各自的推理设置，或通过 API 请求的 `reasoning_effort` 字段指定。

要检查 Lares 实际发送的设置，发送一条简短消息，打开 **Trajectory**，选择对应请求，查看 **Options**。选择 Low 时，会显示 `"reasoningEffort": "low"`。这表示请求中携带了该设置。客户端可以明确选择与模型卡片默认值不同的档位。

市场中的 [Glimmer 1.5 NVFP4 (Basalt)](https://www.olares.com/market/app/market.olares/basaltmuseglimmer15nvfp4) 应用使用上述推理档位，默认为 `low`。
