---
title: 在 Olares 上部署本地大模型
connectionVersion: "1.12.7"
connectionLatestPath: /zh/use-cases/llm-base-apps
outline: [2, 3]
description: 在 Olares 上使用 Ollama、llama.cpp、vLLM、SGLang、Strata 或 Basalt 部署本地大模型，配置模型来源、显存和上下文长度。
head:
  - - meta
    - name: keywords
      content: Olares, Router, Engine Base, 本地大模型, Ollama, vLLM, llama.cpp, SGLang, Strata, Basalt, 模型部署
doc_version: "2.5"
doc_updated: "2026-12-30"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/llm-base-apps.md)为准。
:::

# 使用 Ollama、llama.cpp、vLLM、SGLang、Strata 和 Basalt 部署本地大模型

<VersionRouteSelect />

Olares 支持 Ollama、llama.cpp、vLLM、SGLang、Strata 和 Basalt 六种推理引擎。每种引擎都有基座应用，可用于创建独立的本地模型服务。

选择适合模型的基座，填写模型来源和运行参数，然后通过 Router 将模型接入 AI 应用。

## 学习目标

- 根据模型格式选择引擎基座。
- 创建模型实例，填写配置并确认模型就绪。
- 调整 GPU 显存需求、上下文长度和引擎启动参数。

## 前提条件 {#开始之前}

Olares 版本需为 1.12.7 或更高版本。使用 1.12.6 时，请切换到页面顶部的旧版教程。

:::tip 获取更多预构建模型
[升级到最新 Olares 版本](/zh/manual/olares/settings/update.md)，可获得更多预构建模型应用。
:::

## 步骤 1：选择本地大模型推理引擎 {#找到引擎基座应用}

根据模型文件格式和使用需求选择引擎基座。

使用系统内存的模型会与其他应用和系统服务共用内存。Olares 如何预留内存、如何应对内存不足，请参阅[内存保护与应用自动停止](../manual/memory-protection.md)。

<div class="engine-comparison">

| 模型来源或需求 | 选择的基座 |
| --- | --- |
| Hugging Face 上的 GGUF 文件。Olares One 推荐使用该引擎 | llama.cpp 引擎基座 |
| Ollama 模型库中的模型标签 | Ollama 引擎基座 |
| Hugging Face 上的 `.safetensors` 权重，需要处理多个并发请求 | vLLM 引擎基座 |
| Hugging Face 上的 `.safetensors` 权重，需要结构化生成或推理优化 | SGLang 引擎基座 |
| 结合系统内存、SSD 和显存，在消费级显卡上运行 Hy4-Flash 等大型 MoE 模型 | Strata 引擎基座 |
| 在 NVIDIA GeForce RTX 50 系列或 RTX PRO Blackwell 显卡上运行 `.basalt` 模型包 | Basalt 引擎基座 |

</div>

:::info 选择 vLLM 或 SGLang
这两种引擎加载模型时，需要支持模型的架构和量化方式。可查看 Hugging Face 模型页的部署说明，选择其中推荐的引擎及版本。例如，AWQ 模型需要引擎支持该模型的 AWQ 量化实现。
:::

1. 打开 Market，搜索“引擎基座”。
2. 在搜索结果中找到所选引擎。

   ![Market 中的引擎基座应用](/images/manual/use-cases/llm-engine-base1.png#bordered)

## 步骤 2：创建并配置本地模型 {#创建新的模型实例}

1. 在所选引擎基座上点击 **View**，然后点击 **Create**。

   ![创建模型实例](/images/manual/olares/llm-base-apps-create-instance2.png#bordered)

2. 为应用及其 Launchpad 快捷方式填写唯一的名称。Strata 和 Basalt 还提供聊天界面的快捷方式，也需要命名。

   | 字段 | 名称示例 | 用途 |
   | --- | --- | --- |
   | **New app name** | `Muse-Glimmer-1.5` | 在 Market 和 Settings 中识别该实例 |
   | **Shortcut name for [client]**<br>Basalt 对应字段为 **Shortcut name for [basaltclient]** | `Muse-Console` | 从 Launchpad 打开模型控制台，查看下载进度和引擎状态 |
   | Strata：**Shortcut name for [strataui]**<br>Basalt：**Shortcut name for [basaltui]** | `Muse-UI` | 从 Launchpad 打开聊天界面，与模型对话 |

3. 点击 **Create**，进入 **Configure environment variables for [New-app-name]** 窗口。

:::info 硬件加速器选择
当设备上有多种可用的硬件加速方式时，Market 会提示选择。只有一种可用方式时，Olares 会自动采用该方式，继续进入实例配置。
:::

<a id="配置引擎环境变量"></a>

<a id="custom-model"></a>

<a id="推荐模型与参数"></a>

按所选引擎填写下面的字段。展开示例可查看一套完整配置。

快速跳转：[llama.cpp](#llama-cpp) / [Ollama](#ollama) / [SGLang](#sglang) / [vLLM](#vllm) / [Strata](#strata) / [Basalt](#basalt)

### 使用 llama.cpp 配置 GGUF 模型 {#llama-cpp}

选择 Hugging Face 上的 GGUF 文件。`<repo>` 包含用户或组织名及仓库名，`<quantization>` 为量化类型，每个实例使用一种量化。

| 字段 | 格式与用途 |
| --- | --- |
| **MODEL_SOURCE** | `hf://<repo> --include <file>.gguf` |
| **MODEL_NAME** | `<repo>:<quantization>` |
| **ENGINE_ARGS** | 包含 `-c <tokens>`，设置上下文 token 数。多个参数用空格分隔 |
| **MODEL_MODE** | 聊天模型选 **Chat**，嵌入模型选 **Embedding**，重排序模型选 **Rerank** |
| **MODEL_SUPPORTS** | 按模型能力选择 **Vision**（图片理解）、**Tools**（工具调用）或 **Thinking**（推理）。嵌入和重排序模型选 **None** |
| **LLAMACPP_REQUIRED_GPU_MEMORY** | 实例启动所需的最小 GPU 显存，单位为 MB 或 Gi，例如 `23Gi` |

下载多个 GGUF 文件时，用逗号分隔完整的 `hf://... --include ...` 条目。

<details>
<summary>示例：Qwen3.6-27B MTP</summary>

模型：Hugging Face 上的 [`unsloth/Qwen3.6-27B-MTP-GGUF`](https://huggingface.co/unsloth/Qwen3.6-27B-MTP-GGUF)，量化参数 `UD-Q4_K_XL`

**MODEL_SOURCE**

```text
hf://unsloth/Qwen3.6-27B-MTP-GGUF --include Qwen3.6-27B-UD-Q4_K_XL.gguf
```

需要处理图片时，在 **MODEL_SOURCE** 中添加配套的视觉投影文件：

```text
hf://unsloth/Qwen3.6-27B-MTP-GGUF --include Qwen3.6-27B-UD-Q4_K_XL.gguf,hf://unsloth/Qwen3.6-27B-MTP-GGUF --include mmproj-F16.gguf
```

**MODEL_NAME**

```text
unsloth/Qwen3.6-27B-MTP-GGUF:UD-Q4_K_XL
```

- **MODEL_MODE**：`Chat`
- **MODEL_SUPPORTS**：`Thinking`, `Tools`

**ENGINE_ARGS**

```text
-c 131072 -ngl all -fa on -ctk q8_0 -ctv q8_0 --jinja -np 1 --spec-type draft-mtp --spec-draft-n-max 2
```

此模型使用 MTP 权重。`--spec-type draft-mtp` 启用 MTP 推测解码，`--spec-draft-n-max 2` 将每轮草稿长度设为最多 2 个 token。

- **LLAMACPP_REQUIRED_GPU_MEMORY**：`23Gi`

</details>

<details>
<summary>备选模型：Qwopus3.6-27B MTP</summary>

模型：Hugging Face 上的 [`Jackrong/Qwopus3.6-27B-v2-MTP-GGUF`](https://huggingface.co/Jackrong/Qwopus3.6-27B-v2-MTP-GGUF)，量化参数 `Q4_K_M`

**MODEL_SOURCE**

```text
hf://Jackrong/Qwopus3.6-27B-v2-MTP-GGUF --include Qwopus3.6-27B-v2-MTP-Q4_K_M.gguf
```

需要处理图片时，在 **MODEL_SOURCE** 中添加配套的视觉投影文件：

```text
hf://Jackrong/Qwopus3.6-27B-v2-MTP-GGUF --include Qwopus3.6-27B-v2-MTP-Q4_K_M.gguf,hf://Jackrong/Qwopus3.6-27B-v2-MTP-GGUF --include mmproj-F32.gguf
```

**MODEL_NAME**

```text
Jackrong/Qwopus3.6-27B-v2-MTP-GGUF:Q4_K_M
```

- **MODEL_MODE**：`Chat`
- **MODEL_SUPPORTS**：`Thinking`, `Tools`

**ENGINE_ARGS**

```text
-c 131072 -ngl all -fa on -ctk q8_0 -ctv q8_0 --jinja -np 1 --spec-type draft-mtp --spec-draft-n-max 2
```

此模型使用 MTP 权重。`--spec-type draft-mtp` 启用 MTP 推测解码，`--spec-draft-n-max 2` 将每轮草稿长度设为最多 2 个 token。

- **LLAMACPP_REQUIRED_GPU_MEMORY**：`23Gi`

</details>

<details>
<summary>示例：使用 BGE-Reranker-v2-m3 进行重排序</summary>

使用此模型，根据文档与查询的相关性，对检索结果重新排序。

模型：Hugging Face 上的 [`gpustack/bge-reranker-v2-m3-GGUF`](https://huggingface.co/gpustack/bge-reranker-v2-m3-GGUF)，量化参数 `Q8_0`

**MODEL_SOURCE**

```text
hf://gpustack/bge-reranker-v2-m3-GGUF --include bge-reranker-v2-m3-Q8_0.gguf
```

**MODEL_NAME**

```text
gpustack/bge-reranker-v2-m3-GGUF:Q8_0
```

- **MODEL_MODE**：`Rerank`
- **MODEL_SUPPORTS**：`None`

**ENGINE_ARGS**

```text
--reranking -c 8192 -b 8192 -ub 8192 -ngl all
```

`--reranking` 启用重排序接口。对于此模型，每组查询与文档的输入总长度不能超过 `-ub` 指定的 token 上限。本例将 `-b` 和 `-ub` 都设为 `8192`。

- **LLAMACPP_REQUIRED_GPU_MEMORY**：本例设为 `4Gi`，可根据设备和实际负载调整。

</details>

### 使用 Ollama 配置模型 {#ollama}

从 Ollama 模型库选择模型及标签。`<model>` 为模型名称，`<tag>` 指定模型版本或量化类型。

| 字段 | 格式与用途 |
| --- | --- |
| **MODEL_SOURCE** | `ollama://<model>:<tag>` |
| **MODEL_NAME** | `<model>:<tag>` |
| **ENGINE_ARGS** | 包含 `OLLAMA_CONTEXT_LENGTH=<tokens>`，设置上下文 token 数。多个参数用空格分隔 |
| **MODEL_MODE** | 聊天模型选 **Chat**，嵌入模型选 **Embedding** |
| **MODEL_SUPPORTS** | 按模型能力选择 **Vision**（图片理解）、**Tools**（工具调用）或 **Thinking**（推理）。嵌入模型选 **None** |
| **OLLAMA_REQUIRED_GPU_MEMORY** | 实例启动所需的最小 GPU 显存，单位为 MB 或 Gi，例如 `23Gi` |

<details>
<summary>示例：Gemma 4 26B</summary>

模型：Ollama 库中的 [`gemma4:26b`](https://ollama.com/library/gemma4:26b)，默认使用 Q4_K_M 量化

**MODEL_SOURCE**

```text
ollama://gemma4:26b
```

**MODEL_NAME**

```text
gemma4:26b
```

- **MODEL_MODE**：`Chat`
- **MODEL_SUPPORTS**：Thinking, Tools, Vision

**ENGINE_ARGS**

```text
OLLAMA_KEEP_ALIVE=-1 OLLAMA_CONTEXT_LENGTH=131072 OLLAMA_FLASH_ATTENTION=1 OLLAMA_KV_CACHE_TYPE=q8_0 OLLAMA_NUM_PARALLEL=1
```

- **OLLAMA_REQUIRED_GPU_MEMORY**：`23Gi`

</details>

:::warning 删除模型标签前
新建的 Ollama 实例共用已下载的模型和标签。在一个实例中删除标签，其他实例也会失去该标签。删除前，请确认没有其他实例在使用它。
:::

:::tip 访问私有模型
每个新实例都有独立的密钥对。创建实例后，请为该实例授权。

1. 打开文件管理器，进入**数据**，找到该实例的目录。
2. 复制 `ollama/id_ed25519.pub` 的内容，将公钥添加到模型仓库。

请勿上传私钥文件 `id_ed25519`。
:::

### 使用 SGLang 配置 Hugging Face 模型 {#sglang}

选择 SGLang 支持的 Hugging Face 模型仓库，其中需包含 `.safetensors` 权重。`<repo>` 包含用户或组织名及仓库名。

| 字段 | 格式与用途 |
| --- | --- |
| **MODEL_SOURCE** | `hf://<repo>` |
| **MODEL_NAME** | `<repo>` |
| **ENGINE_ARGS** | 包含 `--context-length <tokens>`，设置上下文 token 数。多个参数用空格分隔 |
| **MODEL_MODE** | 聊天模型选 **Chat**，嵌入模型选 **Embedding** |
| **MODEL_SUPPORTS** | 按模型能力选择 **Vision**（图片理解）、**Tools**（工具调用）或 **Thinking**（推理）。嵌入模型选 **None** |
| **SGLANG_REQUIRED_GPU_MEMORY** | 实例启动所需的最小 GPU 显存，单位为 MB 或 Gi，例如 `23Gi` |

<details>
<summary>示例：Qwen3.5-9B AWQ</summary>

模型：Hugging Face 上的 [`Qwen3.5-9B-AWQ-4bit`](https://huggingface.co/cyankiwi/Qwen3.5-9B-AWQ-4bit)

**MODEL_SOURCE**

```text
hf://cyankiwi/Qwen3.5-9B-AWQ-4bit
```

**MODEL_NAME**

```text
cyankiwi/Qwen3.5-9B-AWQ-4bit
```

- **MODEL_MODE**：`Chat`
- **MODEL_SUPPORTS**：`Thinking`、`Tools`、`Vision`

**ENGINE_ARGS**

```text
--context-length 65536 --mem-fraction-static 0.85 --chunked-prefill-size 4096 --reasoning-parser qwen3 --tool-call-parser qwen3_coder
```

此示例使用 `--reasoning-parser qwen3` 提取推理内容，使用 `--tool-call-parser qwen3_coder` 解析工具调用。更换模型家族时，按新模型的部署说明选择解析器。

- **SGLANG_REQUIRED_GPU_MEMORY**：`23Gi`

</details>

### 使用 vLLM 配置 Hugging Face 模型 {#vllm}

新建的 vLLM 实例支持 NVIDIA 显卡以及 AMD 和 Intel 独立显卡。

:::info 沿用旧实例的设置
更新引擎基座不会更改已有实例。新实例共用模型文件，各自保留独立的配置。如需沿用旧实例的设置，请参照旧实例 Cache 目录中的配置，在新实例中重新设置。

如果使用 NVIDIA 版 vLLM 0.35.0，启动实例前还需检查以下几项。

- 确认模型受支持。此版本已不再支持 Mamba1 和 DBRX。
- 从 `ENGINE_ARGS` 中移除 `--mamba-cache-mode`、`--disable-cascade-attn` 和 `--log-config-file`。
- 如果使用了自定义的 Python 3.12 二进制扩展，请针对 Python 3.14 重新编译。
:::

选择 vLLM 支持的 Hugging Face 模型仓库，其中需包含 `.safetensors` 权重。`<repo>` 包含用户或组织名及仓库名。

| 字段 | 格式与用途 |
| --- | --- |
| **MODEL_SOURCE** | `hf://<repo>` |
| **MODEL_NAME** | `<repo>` |
| **ENGINE_ARGS** | 包含 `--max-model-len <tokens>`，设置上下文 token 数。多个参数用空格分隔 |
| **MODEL_MODE** | 聊天模型选 **Chat**，嵌入模型选 **Embedding** |
| **MODEL_SUPPORTS** | 按模型能力选择 **Vision**（图片理解）、**Tools**（工具调用）或 **Thinking**（推理）。嵌入模型选 **None** |
| **VLLM_REQUIRED_GPU_MEMORY** | 实例启动所需的最小 GPU 显存，单位为 MB 或 Gi，例如 `23Gi` |

<details>
<summary>示例：Gemma-4-12B AWQ</summary>

模型：Hugging Face 上的 [`gemma-4-12B-it-AWQ-INT4`](https://huggingface.co/cyankiwi/gemma-4-12B-it-AWQ-INT4)

**MODEL_SOURCE**

```text
hf://cyankiwi/gemma-4-12B-it-AWQ-INT4
```

**MODEL_NAME**

```text
cyankiwi/gemma-4-12B-it-AWQ-INT4
```

- **MODEL_MODE**：`Chat`
- **MODEL_SUPPORTS**：`Thinking`、`Tools`、`Vision`

**ENGINE_ARGS**

```text
--max-model-len 65536 --gpu-memory-utilization 0.9 --tensor-parallel-size 1 --max-num-batched-tokens 8192 --tool-call-parser gemma4 --reasoning-parser gemma4 --enable-prefix-caching --enable-auto-tool-choice
```

此示例的推理和工具调用解析器均使用 `gemma4`。`--enable-auto-tool-choice` 允许模型自行选择工具调用。更换模型家族时，按新模型的部署说明调整解析器。

- **VLLM_REQUIRED_GPU_MEMORY**：`23Gi`

</details>

### 使用 Strata 配置模型 {#strata}

从 Hugging Face 选择 Strata 支持的模型包及配套文件。`<repo>` 包含用户或组织名及仓库名，`<file>` 为文件名，`<model-name>` 为自定义的模型服务名称。

:::info Strata 配置入口
模型来源和能力通过 `MODEL_SOURCE`、`MODEL_NAME` 和 `MODEL_SUPPORTS` 配置。GPU 由 Olares 按应用的硬件支持情况和设备资源分配。基座负责生成模型路径和服务地址。`ENGINE_ARGS` 用于推理参数。
:::

| 字段 | 格式与用途 |
| --- | --- |
| **MODEL_SOURCE** | `hf://<repo> --include <file>`。包含主模型及其必需的附加文件 |
| **MODEL_NAME** | `<model-name>`，用于标识模型服务 |
| **ENGINE_ARGS** | 包含 `--context <tokens>`，设置上下文 token 数。多个参数用空格分隔。常用调优项见 [Strata 启动参数](#strata-tuning) |
| **MODEL_SUPPORTS** | 按模型能力选择 **Vision**（图片理解）、**Tools**（工具调用）或 **Thinking**（推理）。无额外能力时选 **None** |
| **STRATA_CPU_LIMIT** | 容器最多可使用的 CPU 核数，例如 `19` |
| **STRATA_MEMORY_LIMIT** | 容器的系统内存上限，例如 `56Gi`。超过上限可能导致容器因内存不足被终止并重启 |
| **STRATA_REQUIRED_GPU_MEMORY** | 实例启动所需的最小 GPU 显存，单位为 MB 或 Gi，例如 `23Gi` |

多个下载项用逗号分隔，每项填写完整的 `hf://... --include ...`。模型包和配套文件应属于同一模型版本。

根据设备资源设置 CPU 和内存上限、GPU 显存需求，并为模型加载与推理预留空间。

<details>
<summary>示例：Hy4-Flash SQ-64</summary>

模型：[strata-engine/Hy4-Flash-Strata](https://huggingface.co/strata-engine/Hy4-Flash-Strata)，使用 SQ-64 模型包。主模型和必需的 Engram 文件合计约占 130 GB 磁盘空间。

:::info 示例资源预算
以下配置按 64 GiB 系统内存、24 GiB 显存、19 个可用 CPU 核和 128K 文本上下文估算。部署时可根据模型加载和长提示词处理期间的内存占用调整上限。
:::

**MODEL_SOURCE**

```text
hf://strata-engine/Hy4-Flash-Strata --include Hy4-Flash-SQ-64.strata,hf://strata-engine/Hy4-Flash-Strata --include Hy4-Flash-Engram-Q8.strata
```

**MODEL_NAME**

```text
hy4-flash-sq-64
```

- **MODEL_SUPPORTS**：`Tools`、`Thinking`

**ENGINE_ARGS**

```text
--context 131072
```

此配置保留默认的 DFly2 草稿模型。需要调整时，可选择以下参数：

| 调整目标 | 填写方式 |
| --- | --- |
| 关闭推测解码 | `--context 131072 --draft off` |
| 使用 Q8 KV 缓存以降低缓存占用 | `--context 131072 -- --kv q8` |
| 使用 FP16 KV 缓存 | `--context 131072 -- --kv fp16` |
| 指定专家数据的显存和系统内存预算 | 在 `ENGINE_ARGS` 中添加 `--vram-experts-gb <GiB>` 和 `--ram-experts-gb <GiB>`，并为其他模型组件和缓冲区留出空间 |

独立的 `--` 将后面的 KV 参数直接传给 Hy4-Flash 引擎。`--kv` 也接受 `auto`，沿用引擎默认设置。专家数据预算决定模型如何分配，下方资源字段决定容器的资源上限和显存需求。

| 资源字段 | 示例值 | 用途 |
| --- | --- | --- |
| **STRATA_CPU_LIMIT** | `19` | 在示例设备上最多使用 19 个 CPU 核 |
| **STRATA_MEMORY_LIMIT** | `56Gi` | 为内存增长留出余量，并为 Olares 和其他服务留下 8 GiB 系统内存 |
| **STRATA_REQUIRED_GPU_MEMORY** | `23Gi` | 调度到至少有 23 GiB 可用显存的 GPU |

预算参考了 Strata 的 [Hy4 内存规划逻辑](https://github.com/Niko1221/Strata/blob/main/terminal/strata_control/hy4_fit.py)。CPU 上限和显存需求可按设备调整。显存较少时，Strata 会将更多模型数据放在系统内存中，或从 SSD 读取。

</details>

### 使用 Basalt 配置模型 {#basalt}

:::info 确认显卡型号
Basalt 需要 NVIDIA GeForce RTX 50 系列或 RTX PRO Blackwell 显卡。Olares One 配备的 RTX 5090 Mobile 符合要求。可前往**设置** > **AI 算力**查看自己的显卡型号，具体请参阅[查看 AI 算力资源](/zh/manual/olares/settings/gpu-resource.md#查看-ai-算力资源)。

应用市场中的 Glimmer 1.5 NVFP4 预构建应用有 Basalt 和 llama.cpp 两个版本，均需要配备 24 GB 显存的 NVIDIA Blackwell 显卡。Basalt 版还要求 NVIDIA R580 或更新的驱动。

自行安装 Olares 的设备还需使用 64 位 Intel 或 AMD 处理器，并安装兼容 CUDA 13 的 NVIDIA 驱动。Basalt 无法仅靠 CPU 运行。
:::

展开 **MODEL_SOURCE** 下拉列表，选择模型包。每个选项都标有模型名称、量化方式和下载大小，选择前先确认磁盘空间充足。括号中的大小是下载文件大小，不是所需显存。

按创建窗口中的顺序填写以下六项：

| 字段 | 填写内容 |
| --- | --- |
| **MODEL_SOURCE** | 从下拉列表选择模型包，例如 **Muse-Glimmer-1.5-30B NVFP4 (18.0 GiB)** |
| **MODEL_NAME** | 为模型服务填写名称，例如 `muse-glimmer-1.5` |
| **MODEL_SUPPORTS** | 按模型包支持的能力选择 **Vision**、**Tools** 或 **Thinking**，可多选。无额外能力时仅选 **None** |
| **BASALT_CPU_LIMIT** | 设置 Basalt 最多可使用的 CPU 核数，范围为 `1` 到 `20` |
| **BASALT_MEMORY_LIMIT** | 设置 Basalt 的系统内存上限，范围为 `2Gi` 到 `84Gi`。请为 Olares 和其他应用留出余量 |
| **BASALT_REQUIRED_GPU_MEMORY** | 分配 `1Gi` 到 `23Gi` 的显存，也可填写等价的 MiB 值，例如 `23552Mi` |

需要图片输入时，选择包含视觉投影器的模型包，并勾选 **Vision**。基座会自动启用图片处理。

<details>
<summary>示例：Muse Glimmer 1.5 NVFP4</summary>

此示例需要 Basalt Engine Base 0.2.7 或更高版本。

在 **MODEL_SOURCE** 中选择 **Muse-Glimmer-1.5-30B NVFP4 (18.0 GiB)**，无需复制 Hugging Face 地址。该模型包支持图片输入，无需单独下载视觉投影文件。

参考下表填写其余字段。资源值以 64 GiB 系统内存、24 GiB 显存和 19 个可用 CPU 核的设备为例。请按自己的设备调整，为 Olares 和其他应用留出余量。

| 字段 | 示例值 |
| --- | --- |
| **MODEL_NAME** | `muse-glimmer-1.5` |
| **MODEL_SUPPORTS** | 选择 **Vision**、**Tools** 和 **Thinking** |
| **BASALT_CPU_LIMIT** | `8` |
| **BASALT_MEMORY_LIMIT** | `40Gi` |
| **BASALT_REQUIRED_GPU_MEMORY** | `23Gi` |

安装完成后，在实例的[环境变量设置](#修改上下文长度或引擎显存比例)中，将 **BASALT_KV** 设为 `nvfp4`。分时模式下，将 **ENGINE_ARGS** 设为 `--max-context 73728 --max-running 4 --reasoning-effort low --vram-reserve-mib 256`。

</details>

## 步骤 3：安装模型应用 {#step-3-安装模型应用}

1. 填完所选引擎的配置后，点击 **Confirm** 保存并开始安装。
2. 在右侧 **Instances** 面板中查看安装进度，等待按钮变为 **Open**。

   ![模型实例安装完成](/images/manual/olares/llm-base-model-instance-installed1.png#bordered)

## 步骤 4：检查模型下载和引擎状态 {#监控部署并配置模型服务}

安装完成后，打开模型应用查看下载进度和引擎启动状态。

使用 Basalt 时，打开在 **Shortcut name for [basaltclient]** 中命名的模型控制台快捷方式。即使独立的 Basalt UI 已经可以打开，也请在模型控制台查看进度。

1. 在 **Instances** 面板或 Launchpad 中打开新建的模型应用。
2. 在默认打开的 **Status** 标签页查看下载进度。模型文件会自动下载。
3. 等待 **Service status** 中的两个状态都就绪：

   | 状态项 | 可以继续的状态 | 含义 |
   | --- | --- | --- |
   | **Model** | **Ready** | 模型文件已下载并校验完成 |
   | **Engine** | **Running** | 推理服务已启动 |

   ![模型控制台就绪](/images/manual/olares/llm-base-model-console-status.png#bordered)

下载完成后，引擎可能仍在加载模型和初始化，Basalt 也需要这一过程。请等待 **Engine** 显示 **Running**。如果任一状态一直未就绪，参见[模型或引擎未就绪](/zh/manual/help/ts-model-engine-not-ready.md)。

Basalt 就绪后，从 Launchpad 打开创建时命名的 UI 快捷方式，例如 **Muse-UI**，即可与模型对话。

## 通过 Olares Router 连接 AI 应用 {#将客户端应用连接到模型服务}

模型就绪后，请参见 [Olares Router：获取连接信息](olares-router.md#从-router-获取连接信息)，获取客户端所需的地址、模型名称和鉴权信息。

## 调整 GPU 显存与模型上下文长度 {#参考资料}

### 调整实例的 GPU 显存需求

在模型实例的环境变量设置中，调整启动所需的最小 GPU 显存。

1. 进入 **Settings** > **Applications**，选择新建的模型实例。
2. 打开 **Manage environment variables**，找到所用引擎的显存需求字段：

   | 引擎 | 字段 |
   | --- | --- |
   | llama.cpp | `LLAMACPP_REQUIRED_GPU_MEMORY` |
   | Ollama | `OLLAMA_REQUIRED_GPU_MEMORY` |
   | SGLang | `SGLANG_REQUIRED_GPU_MEMORY` |
   | vLLM | `VLLM_REQUIRED_GPU_MEMORY` |
   | Strata | `STRATA_REQUIRED_GPU_MEMORY` |
   | Basalt | `BASALT_REQUIRED_GPU_MEMORY` |

3. 点击字段旁的编辑图标，填写显存值，单位为 MB 或 Gi，例如 `23Gi`。时间分片或独占模式下，需小于总显存。显存分片模式下，需小于剩余显存。支持 CPU 模式的引擎在该模式下填 `0`。Basalt 必须填写 `1Gi` 到 `23Gi`，不支持 CPU 模式。
4. 保存修改，然后点击 **Apply**。
5. 打开模型应用，确认 **Model** 为 **Ready**、**Engine** 为 **Running**。

### 查看引擎的上下文长度 {#在-router-中查看模型详情}

有关模型卡片、精确 token 数值和客户端设置，请参见[在 Router 中查看上下文长度](olares-router.md#查看上下文长度)。

使用 Basalt 时，在实例的 **Manage environment variables** 中查看 **BASALT_MAX_CONTEXT**。如果已经在 **ENGINE_ARGS** 中设置了 `--max-context`，则用该参数的值设置客户端上下文长度。

### 修改上下文长度或引擎显存比例

对于提供可编辑 **Engine args** 的本地模型，按[在 Router 中修改引擎启动参数](olares-router.md#修改引擎启动参数)操作，包括保存参数、等待引擎重启和同步客户端上下文设置。

需要让客户端选择推理档位时，请参见[在 Router 中配置推理强度](olares-router.md#配置推理强度-thinking-effort)。

Basalt 的上下文长度、KV 缓存精度和额外引擎参数在创建时使用默认值。安装后可按以下步骤调整：

1. 进入 **Settings** > **Applications**，选择所用实例，打开 **Manage environment variables**。
2. 修改所需字段：

   | 字段 | 调整方式 |
   | --- | --- |
   | **BASALT_MAX_CONTEXT** | 默认为 `262144` token，可设置为 `32768` 到 `262144`。希望缩短上下文、减少内存占用时，可填 `32768` |
   | **BASALT_KV** | 默认为 `fp16`。上方的 Muse Glimmer 示例可选 `nvfp4`，减少缓存占用。其他模型需先确认支持的缓存类型 |
   | **ENGINE_ARGS** | 默认留空。可添加[并发请求](#basalt-tuning)等推理选项，多个参数用空格分隔 |

3. 修改 **BASALT_MAX_CONTEXT** 或 **BASALT_KV** 后，删除 **ENGINE_ARGS** 中对应的 `--max-context` 或 `--kv` 参数，避免其覆盖刚修改的字段。
4. 保存后点击 **Apply**，等待 **Engine** 显示 **Running** 再使用模型。修改上下文长度后，将客户端的值同步设为该长度或更小。

## 推理引擎启动参数 {#引擎调优参数}

通过 `ENGINE_ARGS` 调整上下文长度、内存占用和并发数。下表保留常用调优项，模型专用设置在上方部署示例中说明。

### llama.cpp {#llama-cpp-tuning}

参数之间用空格分隔，例如 `-c 65536 -np 1 -ngl all -fa on`。基座也接受 `LLAMA_ARG_*=value` 格式的环境变量。完整参数和适用范围见 [llama.cpp 官方文档](https://github.com/ggml-org/llama.cpp/blob/master/tools/server/README.md)。

| 参数 | 用途 | 示例值 |
| --- | --- | --- |
| `-c` / `--ctx-size` | 上下文 token 预算。使用多个并发槽位时，需查看服务实际报告的单槽位上下文长度。 | `65536` |
| `-np` / `--parallel` | 并发请求槽位数。设为 `1` 时，上下文预算供单个请求使用。 | `1` |
| `-ngl` / `--gpu-layers` | 放到 GPU 上的模型层数。`all` 表示全部层。减小层数可降低显存占用。 | `all` |
| `-fa` / `--flash-attn` | Flash Attention 模式。 | `on`、`off` 或 `auto` |
| `-ctk` / `-ctv` | K 和 V 缓存的数据类型。量化缓存可节省内存，支持的组合取决于模型和后端。 | `q8_0` |
| `-t` / `--threads` | 生成时使用的 CPU 线程数。 | `8` |
| `--jinja` | 启用 Jinja 对话模板，包括工具调用所需的模板。 | 无需填值 |

### Ollama {#Ollama-tuning}

使用空格分隔的环境变量赋值，例如 `OLLAMA_CONTEXT_LENGTH=8192 OLLAMA_NUM_PARALLEL=1`。这些参数配置 Ollama 服务。`temperature` 等请求参数在客户端或 API 请求中设置。完整参数和适用范围见 [Ollama 官方文档](https://docs.ollama.com/faq)。

| 参数 | 用途 | 示例值 |
| --- | --- | --- |
| `OLLAMA_CONTEXT_LENGTH` | 默认上下文长度，单位为 token。 | `8192` |
| `OLLAMA_KEEP_ALIVE` | 请求结束后模型保留在内存中的时间。基座默认值为 `-1`，表示一直保留。 | `-1` 或 `5m` |
| `OLLAMA_FLASH_ATTENTION` | 启用 Flash Attention。量化 KV 缓存时需要开启。 | `1` |
| `OLLAMA_KV_CACHE_TYPE` | KV 缓存精度。降低精度可减少内存占用，也可能影响输出质量。 | `f16`、`q8_0` 或 `q4_0` |
| `OLLAMA_NUM_PARALLEL` | 每个模型同时处理的请求数。并发越高，上下文所需内存越多。 | `1` |
| `OLLAMA_MAX_QUEUE` | 排队请求数上限，超出后拒绝新请求。 | `64` |

### SGLang {#SGLang-tuning}

参数之间用空格分隔，例如 `--context-length 65536 --mem-fraction-static 0.85`。完整参数和适用范围见 [SGLang 官方文档](https://docs.sglang.io/docs/advanced_features/server_arguments)。

:::warning SGLang 0.5.23 参数变更
该版本已移除 `--speculative-skip-dp-mlp-sync`。旧配置中保留此参数会导致启动失败。
:::

| 参数 | 用途 | 示例值 |
| --- | --- | --- |
| `--context-length` | 最大序列长度，单位为 token。 | `65536` |
| `--mem-fraction-static` | 为模型权重和 KV 缓存预留的显存比例，其余空间用于动态分配。 | `0.85` |
| `--chunked-prefill-size` | 每个预填充块的 token 数。减小可降低预填充内存峰值，但也可能降低提示词处理吞吐。 | `4096` |
| `--max-running-requests` | 同时运行的请求数上限。 | `4` |
| `--tp-size` | 张量并行使用的 GPU 数量。 | `1` |
| `--kv-cache-dtype` | KV 缓存数据类型，需模型和 GPU 支持。 | `auto` 或 `fp8_e4m3` |

### vLLM {#vLLM-tuning}

参数之间用空格分隔，例如 `--max-model-len 65536 --gpu-memory-utilization 0.9`。显存利用率以引擎可见的显存为基准。在 Olares 上，`VLLM_REQUIRED_GPU_MEMORY` 决定这部分显存预算。完整参数和适用范围见 [vLLM 官方文档](https://docs.vllm.ai/en/latest/configuration/engine_args/)。

:::tip 为 vLLM 留出显存余量
使用 vLLM 0.34.0 的基座默认启用可扩展 KV 缓存，显存利用率默认值为 `1.0`。设置较低的 `--gpu-memory-utilization`（如 `0.9`），可在已分配的显存预算内留出余量。
:::

| 参数 | 用途 | 示例值 |
| --- | --- | --- |
| `--max-model-len` | 最大序列长度，包括输入和输出 token。 | `65536` |
| `--gpu-memory-utilization` | 引擎可见显存中用于推理的比例。 | `0.9` |
| `--tensor-parallel-size` | 张量并行使用的 GPU 数量。 | `1` |
| `--max-num-seqs` | 每轮处理的序列数量上限。 | `4` |
| `--max-num-batched-tokens` | 每轮处理的 token 数上限。结合并发数和分块预填充设置，在吞吐与延迟之间取舍。 | `8192` |
| `--enable-prefix-caching` | 复用相同提示词前缀的 KV 缓存。 | 无需填值 |
| `--kv-cache-dtype` | KV 缓存数据类型，需模型和 GPU 支持。 | `auto` 或 `fp8` |

### Strata {#strata-tuning}

参数之间用空格分隔。草稿模型、KV 缓存和专家数据加载方式由所选模型家族决定。按模型家族查看可用模型、内存需求和配置选项，请参阅 [Strata 模型家族指南](https://github.com/Niko1221/Strata/blob/main/docs/MODELS.md)。启动参数的用法见 [Strata 启动参数参考](https://github.com/Niko1221/Strata/blob/main/docs/TERMINAL_LAUNCH.md)。

| 参数 | 用途和适用范围 | 示例值 |
| --- | --- | --- |
| `--context` | 上下文长度，单位为 token。基座也接受 `--max-context` 和 `--ctx` 两个别名。 | `131072` |
| `--draft` | 控制推测解码。`off` 关闭草稿模型，启用时按模型家族选择。 | `off` |

### Basalt {#basalt-tuning}

上方的 Muse Glimmer 示例通过 `--max-running 4` 允许最多四个请求并发运行。在 **ENGINE_ARGS** 中调整并发数时，保留其他参数。有足够的内存余量时再增加并发数。

添加其他参数时，用空格分隔。在 **MODEL_SOURCE** 中选择模型，在 **MODEL_NAME** 中填写名称。服务地址、GPU 选择和网络由基座自动管理。

| 参数 | 用途和适用范围 | 示例值 |
| --- | --- | --- |
| `--max-context` | 设置上下文长度，单位为 token。该参数优先于 `BASALT_MAX_CONTEXT` | `32768` |
| `--kv` | 选择模型支持的 KV 缓存精度。该参数优先于 `BASALT_KV` | Muse Glimmer 1.5 可用 `nvfp4` |
| `--max-running` | 设置支持批处理的模型的并发请求数上限。保留 `1` 时，每次处理一个请求 | `4` |
| `--spec` | 对支持此选项的模型，设为 `0` 可关闭推测解码 | `0` |
| `--ple-io` | 使用 DeepSeek 或 Hy4-flash 时，保留 `direct` 可从 SSD 读取 n-gram 表。选择 `ram` 可将整张表保留在系统内存中，加快访问，但需预留足够内存 | `direct` |

添加模型专用参数前，先查看对应的 [Basalt 模型指南](https://github.com/jesdga95/basalt/blob/main/docs/models/index.md)。完整参数列表见 [Basalt 0.10.0 配置参考](https://github.com/jesdga95/basalt/blob/v0.10.0/docs/configuration/index.md)。

## 了解更多

- [通过 Olares Router 连接 AI 应用](olares-router.md#从-router-获取连接信息)：获取 AI 客户端所需的连接信息。
- [排查模型或引擎未就绪](/zh/manual/help/ts-model-engine-not-ready.md)：查找模型迟迟未就绪的原因。
- [读懂 Qwen 模型名称（英文）](https://www.olares.com/blog/qwen-model-names-explained/)：了解参数量以及 `35B-A3B`、`Flash-Next`、`Thinking` 等标识的含义。
- [Basalt 的 Muse Glimmer 1.5 模型指南（英文）](https://github.com/jesdga95/basalt/blob/main/docs/models/museglimmer.md)：查看支持的上下文、KV 缓存格式、图片输入和推理档位。
- [在 Olares 上使用 Strata 引擎基座（英文）](https://www.olares.com/blog/how-to-use-strata-olares/)：部署 Inkling 2 Mini，在 Strata UI 中对话，并通过 Router 连接 Cline。
