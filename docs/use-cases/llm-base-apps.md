---
title: Run local LLMs on Olares
connectionVersion: "1.12.7"
connectionLatestPath: /use-cases/llm-base-apps
outline: [2, 3]
description: Deploy local LLMs on Olares with Ollama, llama.cpp, vLLM, SGLang, Strata, or Basalt. Configure model sources, GPU memory, and context length.
head:
  - - meta
    - name: keywords
      content: Olares, Router, Engine Base, self-hosted LLM, Ollama, vLLM, llama.cpp, SGLang, Strata, Basalt, run LLM locally
doc_version: "2.5"
doc_updated: "2026-12-30"
---

# Run local LLMs with Ollama, llama.cpp, vLLM, SGLang, Strata, and Basalt

<VersionRouteSelect />

Olares supports six inference engines: Ollama, llama.cpp, vLLM, SGLang, Strata, and Basalt. Each engine has a base app for creating an independent local model service.

Choose the base app for your model, configure its source and startup settings, and connect AI apps through Router.

## Learning objectives

- Choose an Engine Base app for your model format.
- Create and configure a model instance, then check that it is ready.
- Adjust GPU memory requirements, context length, and engine startup arguments.

## Prerequisites {#before-you-start}

Use Olares 1.12.7 or later. For Olares 1.12.6, select the older guide at the top of this page.

:::tip Access more pre-built models
[Upgrade to the latest Olares version](/manual/olares/settings/update.md) for access to a wider range of pre-built model apps.
:::

## Step 1: Choose a local LLM inference engine {#locate-engine-base-apps}

Choose an Engine Base app based on the model's file format and your workload.

Models that use system RAM share it with other apps and system services. See [Memory protection and automatic app stops](../manual/memory-protection.md) for how Olares reserves RAM and responds when memory runs low.

<div class="engine-comparison">

| Model source or need | Engine Base app |
| --- | --- |
| GGUF files from Hugging Face. Recommended for Olares One | llama.cpp Engine Base |
| Model tags from the Ollama library | Ollama Engine Base |
| Hugging Face `.safetensors` weights, serving multiple concurrent requests | vLLM Engine Base |
| Hugging Face `.safetensors` weights, structured generation or reasoning optimizations | SGLang Engine Base |
| Run large MoE models such as Hy4-Flash on a consumer GPU by using system RAM and SSD storage alongside GPU memory | Strata Engine Base |
| Run `.basalt` model packs on NVIDIA GeForce RTX 50 Series or RTX PRO Blackwell GPUs | Basalt Engine Base |

</div>

:::info Choosing vLLM or SGLang
The engine needs to support the model architecture and quantization method. Check the deployment instructions on the Hugging Face model page for a recommended engine and version. For example, an AWQ model requires support for that model's AWQ implementation.
:::

1. Open Market and search for "Engine Base".
2. Find your chosen engine in the results.

   ![Engine Base apps in Market](/images/manual/use-cases/llm-engine-base1.png#bordered)

## Step 2: Create and configure a local model {#create-a-new-model-instance}

1. Click **View** on your chosen Engine Base app, then click **Create**.

   ![Create a model instance](/images/manual/olares/llm-base-apps-create-instance2.png#bordered)

2. Give the app and its Launchpad shortcuts unique names. Strata and Basalt also include a shortcut for their chat UI.

   | Field | Example name | Purpose |
   | --- | --- | --- |
   | **New app name** | `Muse-Glimmer-1.5` | Identify the instance in Market and Settings |
   | **Shortcut name for [client]**<br>For Basalt: **Shortcut name for [basaltclient]** | `Muse-Console` | Open the model console from Launchpad to follow downloads and engine status |
   | Strata: **Shortcut name for [strataui]**<br>Basalt: **Shortcut name for [basaltui]** | `Muse-UI` | Open the chat UI from Launchpad to talk to the model |

3. Click **Create** to open **Configure environment variables for [New-app-name]**.

:::info Hardware accelerator selection
Market prompts you to choose when several hardware acceleration modes are available on your device. With one available mode, Olares selects it automatically and continues to instance configuration.
:::

<a id="configure-engine-environment-variables"></a>

<a id="custom-model"></a>

<a id="recommended-models-and-parameters"></a>

Fill in the fields for your chosen engine below. Expand an example to see a complete configuration.

Jump to: [llama.cpp](#llama-cpp) / [Ollama](#ollama) / [SGLang](#sglang) / [vLLM](#vllm) / [Strata](#strata) / [Basalt](#basalt)

### Configure llama.cpp for GGUF models {#llama-cpp}

Choose a GGUF file from Hugging Face. `<repo>` includes the user or organization and repository name. `<quantization>` is the quantization type, with one type per instance.

| Field | Format and purpose |
| --- | --- |
| **MODEL_SOURCE** | `hf://<repo> --include <file>.gguf` |
| **MODEL_NAME** | `<repo>:<quantization>` |
| **ENGINE_ARGS** | Include `-c <tokens>` for context length in tokens. Separate arguments with spaces |
| **MODEL_MODE** | **Chat** for chat models, **Embedding** for embedding models, or **Rerank** for reranking models |
| **MODEL_SUPPORTS** | Select supported capabilities: **Vision** for images, **Tools** for tool calling, or **Thinking** for reasoning. Use **None** for embedding and reranking models |
| **LLAMACPP_REQUIRED_GPU_MEMORY** | Minimum GPU memory needed to start, in MB or Gi, such as `23Gi` |

For multiple GGUF files, separate complete `hf://... --include ...` entries with commas.

<details>
<summary>Example: Qwen3.6-27B MTP</summary>

Model: [`unsloth/Qwen3.6-27B-MTP-GGUF`](https://huggingface.co/unsloth/Qwen3.6-27B-MTP-GGUF), quantized to `UD-Q4_K_XL`

**MODEL_SOURCE**

```text
hf://unsloth/Qwen3.6-27B-MTP-GGUF --include Qwen3.6-27B-UD-Q4_K_XL.gguf
```

For image input, add the matching vision projector to **MODEL_SOURCE**:

```text
hf://unsloth/Qwen3.6-27B-MTP-GGUF --include Qwen3.6-27B-UD-Q4_K_XL.gguf,hf://unsloth/Qwen3.6-27B-MTP-GGUF --include mmproj-F16.gguf
```

**MODEL_NAME**

```text
unsloth/Qwen3.6-27B-MTP-GGUF:UD-Q4_K_XL
```

- **MODEL_MODE**: `Chat`
- **MODEL_SUPPORTS**: `Thinking`, `Tools`

**ENGINE_ARGS**

```text
-c 131072 -ngl all -fa on -ctk q8_0 -ctv q8_0 --jinja -np 1 --spec-type draft-mtp --spec-draft-n-max 2
```

This model includes MTP weights. `--spec-type draft-mtp` enables MTP speculative decoding, and `--spec-draft-n-max 2` caps each draft at two tokens.

- **LLAMACPP_REQUIRED_GPU_MEMORY**: `23Gi`

</details>

<details>
<summary>Alternative: Qwopus3.6-27B MTP</summary>

Model: [`Jackrong/Qwopus3.6-27B-v2-MTP-GGUF`](https://huggingface.co/Jackrong/Qwopus3.6-27B-v2-MTP-GGUF), quantized to `Q4_K_M`

**MODEL_SOURCE**

```text
hf://Jackrong/Qwopus3.6-27B-v2-MTP-GGUF --include Qwopus3.6-27B-v2-MTP-Q4_K_M.gguf
```

For image input, add the matching vision projector to **MODEL_SOURCE**:

```text
hf://Jackrong/Qwopus3.6-27B-v2-MTP-GGUF --include Qwopus3.6-27B-v2-MTP-Q4_K_M.gguf,hf://Jackrong/Qwopus3.6-27B-v2-MTP-GGUF --include mmproj-F32.gguf
```

**MODEL_NAME**

```text
Jackrong/Qwopus3.6-27B-v2-MTP-GGUF:Q4_K_M
```

- **MODEL_MODE**: `Chat`
- **MODEL_SUPPORTS**: `Thinking`, `Tools`

**ENGINE_ARGS**

```text
-c 131072 -ngl all -fa on -ctk q8_0 -ctv q8_0 --jinja -np 1 --spec-type draft-mtp --spec-draft-n-max 2
```

This model includes MTP weights. `--spec-type draft-mtp` enables MTP speculative decoding, and `--spec-draft-n-max 2` caps each draft at two tokens.

- **LLAMACPP_REQUIRED_GPU_MEMORY**: `23Gi`

</details>

<details>
<summary>Example: BGE-Reranker-v2-m3 for reranking</summary>

Use this model to reorder retrieved documents by their relevance to a query.

Model: [`gpustack/bge-reranker-v2-m3-GGUF`](https://huggingface.co/gpustack/bge-reranker-v2-m3-GGUF), quantized to `Q8_0`

**MODEL_SOURCE**

```text
hf://gpustack/bge-reranker-v2-m3-GGUF --include bge-reranker-v2-m3-Q8_0.gguf
```

**MODEL_NAME**

```text
gpustack/bge-reranker-v2-m3-GGUF:Q8_0
```

- **MODEL_MODE**: `Rerank`
- **MODEL_SUPPORTS**: `None`

**ENGINE_ARGS**

```text
--reranking -c 8192 -b 8192 -ub 8192 -ngl all
```

`--reranking` enables the reranking endpoint. For this model, each query and document pair must fit within the `-ub` token limit. This example sets both `-b` and `-ub` to `8192`.

- **LLAMACPP_REQUIRED_GPU_MEMORY**: `4Gi` for this example. Adjust it for your device and workload.

</details>

### Configure models with Ollama {#ollama}

Choose a model and tag from the Ollama library. `<model>` is the model name, and `<tag>` identifies its version or quantization.

| Field | Format and purpose |
| --- | --- |
| **MODEL_SOURCE** | `ollama://<model>:<tag>` |
| **MODEL_NAME** | `<model>:<tag>` |
| **ENGINE_ARGS** | Include `OLLAMA_CONTEXT_LENGTH=<tokens>` for context length in tokens. Separate arguments with spaces |
| **MODEL_MODE** | **Chat** for chat models or **Embedding** for embedding models |
| **MODEL_SUPPORTS** | Select supported capabilities: **Vision** for images, **Tools** for tool calling, or **Thinking** for reasoning. Use **None** for embedding models |
| **OLLAMA_REQUIRED_GPU_MEMORY** | Minimum GPU memory needed to start, in MB or Gi, such as `23Gi` |

<details>
<summary>Example: Gemma 4 26B</summary>

Model: [`gemma4:26b`](https://ollama.com/library/gemma4:26b) from the Ollama library, which defaults to Q4_K_M quantization

**MODEL_SOURCE**

```text
ollama://gemma4:26b
```

**MODEL_NAME**

```text
gemma4:26b
```

- **MODEL_MODE**: `Chat`
- **MODEL_SUPPORTS**: Thinking, Tools, Vision

**ENGINE_ARGS**

```text
OLLAMA_KEEP_ALIVE=-1 OLLAMA_CONTEXT_LENGTH=131072 OLLAMA_FLASH_ATTENTION=1 OLLAMA_KV_CACHE_TYPE=q8_0 OLLAMA_NUM_PARALLEL=1
```

- **OLLAMA_REQUIRED_GPU_MEMORY**: `23Gi`

</details>

:::warning Before you delete a model tag
New Ollama instances share downloaded models and tags. Deleting a tag removes it from every instance that shares it. Check which instances use the tag first.
:::

:::tip Access a private model
Each new instance has its own key pair. After you create the instance:

1. In Files, open **Data** and select the instance's directory.
2. Copy the contents of `ollama/id_ed25519.pub` and add the public key to the model registry.

Keep the private key (`id_ed25519`) on your device.
:::

### Configure SGLang for Hugging Face models {#sglang}

Choose a Hugging Face repository with `.safetensors` weights supported by SGLang. `<repo>` includes the user or organization and repository name.

| Field | Format and purpose |
| --- | --- |
| **MODEL_SOURCE** | `hf://<repo>` |
| **MODEL_NAME** | `<repo>` |
| **ENGINE_ARGS** | Include `--context-length <tokens>` for context length in tokens. Separate arguments with spaces |
| **MODEL_MODE** | **Chat** for chat models or **Embedding** for embedding models |
| **MODEL_SUPPORTS** | Select supported capabilities: **Vision** for images, **Tools** for tool calling, or **Thinking** for reasoning. Use **None** for embedding models |
| **SGLANG_REQUIRED_GPU_MEMORY** | Minimum GPU memory needed to start, in MB or Gi, such as `23Gi` |

<details>
<summary>Example: Qwen3.5-9B AWQ</summary>

Model: [`Qwen3.5-9B-AWQ-4bit`](https://huggingface.co/cyankiwi/Qwen3.5-9B-AWQ-4bit) from Hugging Face

**MODEL_SOURCE**

```text
hf://cyankiwi/Qwen3.5-9B-AWQ-4bit
```

**MODEL_NAME**

```text
cyankiwi/Qwen3.5-9B-AWQ-4bit
```

- **MODEL_MODE**: `Chat`
- **MODEL_SUPPORTS**: `Thinking`, `Tools`, `Vision`

**ENGINE_ARGS**

```text
--context-length 65536 --mem-fraction-static 0.85 --chunked-prefill-size 4096 --reasoning-parser qwen3 --tool-call-parser qwen3_coder
```

This example uses `--reasoning-parser qwen3` to extract reasoning and `--tool-call-parser qwen3_coder` to parse tool calls. When changing model families, choose parsers from the new model's deployment instructions.

- **SGLANG_REQUIRED_GPU_MEMORY**: `23Gi`

</details>

### Configure vLLM for Hugging Face models {#vllm}

New vLLM instances support NVIDIA GPUs and discrete AMD and Intel GPUs.

:::info Reuse settings from an existing instance
Updating the base app leaves existing instances unchanged. New instances share model files but have separate settings. To reuse settings from the old instance's Cache directory, apply them to the new instance.

For vLLM 0.35.0 on NVIDIA, check the following before you start the instance:

- Choose a supported model. Mamba1 and DBRX are no longer supported.
- Remove `--mamba-cache-mode`, `--disable-cascade-attn`, and `--log-config-file` from `ENGINE_ARGS`.
- If you use custom Python 3.12 binary extensions, rebuild them for Python 3.14.
:::

Choose a Hugging Face repository with `.safetensors` weights supported by vLLM. `<repo>` includes the user or organization and repository name.

| Field | Format and purpose |
| --- | --- |
| **MODEL_SOURCE** | `hf://<repo>` |
| **MODEL_NAME** | `<repo>` |
| **ENGINE_ARGS** | Include `--max-model-len <tokens>` for context length in tokens. Separate arguments with spaces |
| **MODEL_MODE** | **Chat** for chat models or **Embedding** for embedding models |
| **MODEL_SUPPORTS** | Select supported capabilities: **Vision** for images, **Tools** for tool calling, or **Thinking** for reasoning. Use **None** for embedding models |
| **VLLM_REQUIRED_GPU_MEMORY** | Minimum GPU memory needed to start, in MB or Gi, such as `23Gi` |

<details>
<summary>Example: Gemma-4-12B AWQ</summary>

Model: [`gemma-4-12B-it-AWQ-INT4`](https://huggingface.co/cyankiwi/gemma-4-12B-it-AWQ-INT4) from Hugging Face

**MODEL_SOURCE**

```text
hf://cyankiwi/gemma-4-12B-it-AWQ-INT4
```

**MODEL_NAME**

```text
cyankiwi/gemma-4-12B-it-AWQ-INT4
```

- **MODEL_MODE**: `Chat`
- **MODEL_SUPPORTS**: `Thinking`, `Tools`, `Vision`

**ENGINE_ARGS**

```text
--max-model-len 65536 --gpu-memory-utilization 0.9 --tensor-parallel-size 1 --max-num-batched-tokens 8192 --tool-call-parser gemma4 --reasoning-parser gemma4 --enable-prefix-caching --enable-auto-tool-choice
```

This example uses `gemma4` for both reasoning and tool-call parsing. `--enable-auto-tool-choice` lets the model choose tool calls. When changing model families, update the parsers using the new model's deployment instructions.

- **VLLM_REQUIRED_GPU_MEMORY**: `23Gi`

</details>

### Configure models with Strata {#strata}

Choose a Strata-supported model pack and its companion files from Hugging Face. `<repo>` includes the user or organization and repository name. `<file>` is the filename, and `<model-name>` is a custom name for the model service.

:::info Strata configuration fields
Use `MODEL_SOURCE`, `MODEL_NAME`, and `MODEL_SUPPORTS` to configure the model and its capabilities. Olares allocates GPU resources based on the app's supported hardware and the resources available on your device. The base app generates model paths and service addresses. Use `ENGINE_ARGS` for inference options.
:::

| Field | Format and purpose |
| --- | --- |
| **MODEL_SOURCE** | `hf://<repo> --include <file>`. Include the model pack and its required companion files |
| **MODEL_NAME** | `<model-name>`, which identifies the model service |
| **ENGINE_ARGS** | Include `--context <tokens>` for context length in tokens. Separate arguments with spaces. See [Strata startup parameters](#strata-tuning) for common options |
| **MODEL_SUPPORTS** | Select supported capabilities: **Vision** for images, **Tools** for tool calling, or **Thinking** for reasoning. Use **None** for a model with no additional capabilities |
| **STRATA_CPU_LIMIT** | Maximum CPU cores the container can use, such as `19` |
| **STRATA_MEMORY_LIMIT** | Container system memory limit, such as `56Gi`. Exceeding it can terminate and restart the container due to an out-of-memory error |
| **STRATA_REQUIRED_GPU_MEMORY** | Minimum GPU memory needed to start, in MB or Gi, such as `23Gi` |

Separate complete `hf://... --include ...` entries with commas. Include the model pack and companion files for the same model version.

Set CPU and RAM limits and the GPU memory requirement to suit your device, with room for model loading and inference.

<details>
<summary>Example: Hy4-Flash SQ-64</summary>

Model: [strata-engine/Hy4-Flash-Strata](https://huggingface.co/strata-engine/Hy4-Flash-Strata), using the SQ-64 pack. The model pack and required Engram file occupy about 130 GB of disk space together.

:::info Example resource budget
These values are estimates for a device with 64 GiB of system RAM, 24 GiB of GPU memory, and 19 available CPU cores, using a 128K text context. Adjust the limits using memory measurements during model loading and long-prompt processing.
:::

**MODEL_SOURCE**

```text
hf://strata-engine/Hy4-Flash-Strata --include Hy4-Flash-SQ-64.strata,hf://strata-engine/Hy4-Flash-Strata --include Hy4-Flash-Engram-Q8.strata
```

**MODEL_NAME**

```text
hy4-flash-sq-64
```

- **MODEL_SUPPORTS**: `Tools`, `Thinking`

**ENGINE_ARGS**

```text
--context 131072
```

This configuration keeps the default DFly2 drafter. Use these options to adjust this model:

| Goal | What to enter |
| --- | --- |
| Disable speculative decoding | `--context 131072 --draft off` |
| Use Q8 KV caching to reduce cache memory | `--context 131072 -- --kv q8` |
| Use FP16 KV caching | `--context 131072 -- --kv fp16` |
| Set GPU and system RAM budgets for expert data | Add `--vram-experts-gb <GiB>` and `--ram-experts-gb <GiB>` to `ENGINE_ARGS`, with headroom for other model components and buffers |

The standalone `--` passes the following KV options directly to the Hy4-Flash engine. `--kv` also accepts `auto` to keep the engine default. Expert budgets control model placement. The resource fields below set container limits and the GPU memory requirement.

| Resource field | Example value | Purpose |
| --- | --- | --- |
| **STRATA_CPU_LIMIT** | `19` | Allow up to 19 CPU cores on this example device |
| **STRATA_MEMORY_LIMIT** | `56Gi` | Allow memory growth while leaving 8 GiB of the device RAM for Olares and other services |
| **STRATA_REQUIRED_GPU_MEMORY** | `23Gi` | Schedule on a GPU with at least 23 GiB available |

The budget is informed by Strata's [Hy4 memory planner](https://github.com/Niko1221/Strata/blob/main/terminal/strata_control/hy4_fit.py). Adjust the CPU limit and GPU memory requirement for your device. With less GPU memory, Strata keeps more model data in RAM or reads it from the SSD.

</details>

### Configure models with Basalt {#basalt}

:::info Check your GPU
Basalt requires an NVIDIA GeForce RTX 50 Series or RTX PRO Blackwell GPU. Olares One's RTX 5090 Mobile meets this requirement. To find your GPU model, open **Settings** > **Accelerator**. See [View accelerator resources](/manual/olares/settings/gpu-resource.md#view-accelerator-resources).

The prebuilt Glimmer 1.5 NVFP4 apps for Basalt and llama.cpp both require an NVIDIA Blackwell GPU with 24 GB of VRAM. The Basalt app also requires NVIDIA driver R580 or later.

For a custom Olares installation, use a 64-bit Intel or AMD computer with an NVIDIA driver compatible with CUDA 13. Basalt cannot run on the CPU alone.
:::

Open the **MODEL_SOURCE** dropdown and choose a model pack. Each option shows the model name, quantization, and download size. Check that you have enough disk space for the selected pack. The size in parentheses is the download size, not the required GPU memory.

Fill in the six fields in the creation window:

| Field | What to enter |
| --- | --- |
| **MODEL_SOURCE** | Select a model pack from the dropdown, such as **Muse-Glimmer-1.5-30B NVFP4 (18.0 GiB)** |
| **MODEL_NAME** | Enter a name for your model service, such as `muse-glimmer-1.5` |
| **MODEL_SUPPORTS** | Select the pack's supported capabilities: **Vision**, **Tools**, or **Thinking**. You can select more than one. Use **None** alone for a model with no additional capabilities |
| **BASALT_CPU_LIMIT** | Set the maximum CPU cores Basalt can use, from `1` to `20` |
| **BASALT_MEMORY_LIMIT** | Set Basalt's system memory limit, from `2Gi` to `84Gi`. Leave room for Olares and other apps |
| **BASALT_REQUIRED_GPU_MEMORY** | Allocate `1Gi` to `23Gi` of GPU memory, or enter the equivalent in MiB, such as `23552Mi` |

For image input, choose a pack that includes a vision projector and select **Vision**. The base app enables image processing automatically.

<details>
<summary>Example: Muse Glimmer 1.5 NVFP4</summary>

This example requires Basalt Engine Base 0.2.7 or later.

In **MODEL_SOURCE**, select **Muse-Glimmer-1.5-30B NVFP4 (18.0 GiB)**. You do not need to copy a Hugging Face URL. This pack supports image input without a separate projector download.

Fill in the remaining fields using the example below. The resource values are for a device with 64 GiB of system RAM, 24 GiB of GPU memory, and 19 available CPU cores. Adjust them for your device, leaving resources for Olares and other apps.

| Field | Example value |
| --- | --- |
| **MODEL_NAME** | `muse-glimmer-1.5` |
| **MODEL_SUPPORTS** | Select **Vision**, **Tools**, and **Thinking** |
| **BASALT_CPU_LIMIT** | `8` |
| **BASALT_MEMORY_LIMIT** | `40Gi` |
| **BASALT_REQUIRED_GPU_MEMORY** | `23Gi` |

After installation, open the instance's [environment settings](#change-context-length-or-gpu-memory-usage) and set **BASALT_KV** to `nvfp4`. In time slicing mode, set **ENGINE_ARGS** to `--max-context 73728 --max-running 4 --reasoning-effort low --vram-reserve-mib 256`.

</details>

## Step 3: Install the model app

1. After filling in the configuration for your chosen engine, click **Confirm** to save it and start installation.
2. Follow installation progress in the **Instances** panel on the right. Wait for the button to change to **Open**.

   ![Model instance installed](/images/manual/olares/llm-base-model-instance-installed1.png#bordered)

## Step 4: Check model download and engine status {#monitor-deployment-and-configure-the-model-service}

After installation, open the model app to follow its download and engine startup progress.

For Basalt, use the model console shortcut you named in **Shortcut name for [basaltclient]**. Follow progress there even if the separate Basalt UI shortcut is already available.

1. Open the new model app from **Instances** or Launchpad.
2. On the default **Status** tab, follow the download progress. Model files download automatically.
3. Wait for both entries under **Service status**:

   | Entry | Ready to continue | Meaning |
   | --- | --- | --- |
   | **Model** | **Ready** | Model files are downloaded and verified |
   | **Engine** | **Running** | The inference service is online |

   ![Model console ready](/images/manual/olares/llm-base-model-console-status.png#bordered)

Model loading and initialization can continue after the download finishes, including with Basalt. Wait for **Engine** to show **Running**. If either status does not become ready, see [Model or engine is not ready](/manual/help/ts-model-engine-not-ready.md).

Once Basalt is ready, open its UI shortcut from Launchpad, such as **Muse-UI**, to chat with the model.

## Connect AI apps through Olares Router {#connect-client-apps-to-the-model-service}

Once the model is ready, follow [Get connection details from Olares Router](olares-router.md#get-connection-details-from-router) to obtain the URL, model name, and authentication details for your client.

## Adjust GPU memory and model context length {#references}

### Adjust the instance's GPU memory requirement

Use the model instance's environment settings to adjust its minimum GPU memory requirement.

1. Go to **Settings** > **Applications** and select your model instance.
2. Open **Manage environment variables** and find the field for your engine:

   | Engine | Field |
   | --- | --- |
   | llama.cpp | `LLAMACPP_REQUIRED_GPU_MEMORY` |
   | Ollama | `OLLAMA_REQUIRED_GPU_MEMORY` |
   | SGLang | `SGLANG_REQUIRED_GPU_MEMORY` |
   | vLLM | `VLLM_REQUIRED_GPU_MEMORY` |
   | Strata | `STRATA_REQUIRED_GPU_MEMORY` |
   | Basalt | `BASALT_REQUIRED_GPU_MEMORY` |

3. Click the edit icon beside the field and enter a memory value in MB or Gi, such as `23Gi`. Keep it below total VRAM in time slicing or exclusive mode, or below remaining VRAM in memory slicing mode. Use `0` for CPU mode on engines that support it. Basalt requires `1Gi` to `23Gi` and does not support CPU mode.
4. Save the change, then click **Apply**.
5. Open the model app and check that **Model** shows **Ready** and **Engine** shows **Running**.

### Check the engine's context length {#view-model-details-in-router}

See [Check the context length in Router](olares-router.md#check-the-context-length) for the model card, exact token values, and client settings.

For Basalt, read **BASALT_MAX_CONTEXT** in the instance's **Manage environment variables**. If you have set `--max-context` in **ENGINE_ARGS**, use that value for your client's context length instead.

### Change context length or GPU memory usage

For local models with editable **Engine args**, follow [Change engine startup arguments in Router](olares-router.md#change-engine-startup-arguments). The procedure covers saving arguments, waiting for the engine restart, and updating the client’s context setting.

To expose selectable reasoning levels to clients, see [Configure thinking effort in Router](olares-router.md#configure-thinking-effort).

For Basalt, context length, KV cache precision, and extra engine arguments use defaults during creation. To adjust them after installation:

1. Go to **Settings** > **Applications**, select your instance, and open **Manage environment variables**.
2. Edit the setting you want to change:

   | Field | What to change |
   | --- | --- |
   | **BASALT_MAX_CONTEXT** | Defaults to `262144` tokens. Choose a value from `32768` to `262144`. For a shorter context that uses less memory, enter `32768` |
   | **BASALT_KV** | Defaults to `fp16`. For the Muse Glimmer example, select `nvfp4` to reduce cache memory use. For other models, check which cache types they support |
   | **ENGINE_ARGS** | Empty by default. Add space-separated options for tasks such as [serving concurrent requests](#basalt-tuning) |

3. If you changed **BASALT_MAX_CONTEXT** or **BASALT_KV**, remove the corresponding `--max-context` or `--kv` option from **ENGINE_ARGS** so it does not override the field you changed.
4. Save and click **Apply**. Wait for **Engine** to show **Running** before using the model again. After changing context length, update the client's setting to match or use a smaller value.

## Inference engine startup parameters {#engine-tuning-arguments}

Use `ENGINE_ARGS` to adjust context length, memory use, and concurrency. The tables below cover common tuning options. Model-specific settings are explained in the deployment examples above.

### llama.cpp {#llama-cpp-tuning}

Enter space-separated flags, such as `-c 65536 -np 1 -ngl all -fa on`. The base app also accepts `LLAMA_ARG_*=value` environment settings. See the [llama.cpp official reference](https://github.com/ggml-org/llama.cpp/blob/master/tools/server/README.md) for the full parameter list and supported configurations.

| Argument | Purpose | Example value |
| --- | --- | --- |
| `-c` / `--ctx-size` | Context token budget. With multiple slots, check the per-slot context reported by the server. | `65536` |
| `-np` / `--parallel` | Number of parallel request slots. Use `1` to dedicate the context budget to one request. | `1` |
| `-ngl` / `--gpu-layers` | Number of layers to offload to the GPU. `all` requests full offload. A smaller count reduces GPU memory use. | `all` |
| `-fa` / `--flash-attn` | Flash Attention mode. | `on`, `off`, or `auto` |
| `-ctk` / `-ctv` | K and V cache data types. Quantized caches use less memory. Supported combinations depend on the model and backend. | `q8_0` |
| `-t` / `--threads` | CPU threads used during generation. | `8` |
| `--jinja` | Enables Jinja chat templates, including templates used for tool calling. | Flag only |

### Ollama {#Ollama-tuning}

Enter space-separated environment assignments, such as `OLLAMA_CONTEXT_LENGTH=8192 OLLAMA_NUM_PARALLEL=1`. These configure the Ollama server. Request options such as `temperature` belong in the client or API request. See the [Ollama official reference](https://docs.ollama.com/faq) for the full parameter list and supported configurations.

| Setting | Purpose | Example value |
| --- | --- | --- |
| `OLLAMA_CONTEXT_LENGTH` | Default context length in tokens. | `8192` |
| `OLLAMA_KEEP_ALIVE` | How long a model stays loaded. The base app defaults to `-1`, which keeps it loaded. | `-1` or `5m` |
| `OLLAMA_FLASH_ATTENTION` | Enables Flash Attention, required for KV cache quantization. | `1` |
| `OLLAMA_KV_CACHE_TYPE` | KV cache precision. Lower precision reduces memory use and can affect output quality. | `f16`, `q8_0`, or `q4_0` |
| `OLLAMA_NUM_PARALLEL` | Requests processed concurrently per model. More parallel requests require more context memory. | `1` |
| `OLLAMA_MAX_QUEUE` | Maximum queued requests before the server rejects additional work. | `64` |

### SGLang {#SGLang-tuning}

Enter space-separated flags, such as `--context-length 65536 --mem-fraction-static 0.85`. See the [SGLang official reference](https://docs.sglang.io/docs/advanced_features/server_arguments) for the full parameter list and supported configurations.

:::warning SGLang 0.5.23 parameter change
This version removes `--speculative-skip-dp-mlp-sync`. Older configurations containing this flag cause startup to fail.
:::

| Argument | Purpose | Example value |
| --- | --- | --- |
| `--context-length` | Maximum sequence length in tokens. | `65536` |
| `--mem-fraction-static` | Fraction of GPU memory reserved for model weights and the KV cache, leaving the rest for dynamic allocations. | `0.85` |
| `--chunked-prefill-size` | Tokens per prefill chunk. Smaller chunks reduce prefill memory peaks but can reduce prompt-processing throughput. | `4096` |
| `--max-running-requests` | Maximum requests running concurrently. | `4` |
| `--tp-size` | Number of GPUs used for tensor parallelism. | `1` |
| `--kv-cache-dtype` | KV cache data type, subject to model and GPU support. | `auto` or `fp8_e4m3` |

### vLLM {#vLLM-tuning}

Enter space-separated flags, such as `--max-model-len 65536 --gpu-memory-utilization 0.9`. GPU utilization is relative to the memory visible to the engine. On Olares, `VLLM_REQUIRED_GPU_MEMORY` sets that GPU memory budget. See the [vLLM official reference](https://docs.vllm.ai/en/latest/configuration/engine_args/) for the full parameter list and supported configurations.

:::tip Leave GPU memory headroom for vLLM
The base app using vLLM 0.34.0 enables extensible KV caching and defaults GPU utilization to `1.0`. A lower `--gpu-memory-utilization` value, such as `0.9`, leaves headroom within the allocated GPU budget.
:::

| Argument | Purpose | Example value |
| --- | --- | --- |
| `--max-model-len` | Maximum sequence length, including input and output tokens. | `65536` |
| `--gpu-memory-utilization` | Fraction of visible GPU memory allocated to the engine. | `0.9` |
| `--tensor-parallel-size` | Number of GPUs used for tensor parallelism. | `1` |
| `--max-num-seqs` | Maximum sequences processed in one iteration. | `4` |
| `--max-num-batched-tokens` | Maximum tokens processed in one iteration. Tune with concurrency and prefill chunking to balance throughput and latency. | `8192` |
| `--enable-prefix-caching` | Reuses cached KV data for shared prompt prefixes. | Flag only |
| `--kv-cache-dtype` | KV cache data type, subject to model and GPU support. | `auto` or `fp8` |

### Strata {#strata-tuning}

Separate arguments with spaces. Drafter, KV cache, and expert-loading options depend on the model family. See the [Strata model family guide](https://github.com/Niko1221/Strata/blob/main/docs/MODELS.md) for available models, memory requirements, and configuration options by family. For launch argument usage, see the [Strata launch reference](https://github.com/Niko1221/Strata/blob/main/docs/TERMINAL_LAUNCH.md).

| Argument | Purpose and scope | Example value |
| --- | --- | --- |
| `--context` | Context length in tokens. The base app also accepts `--max-context` and `--ctx` as aliases. | `131072` |
| `--draft` | Controls speculative decoding. `off` disables drafting. Choose an enabled drafter for the model family. | `off` |

### Basalt {#basalt-tuning}

The Muse Glimmer example uses `--max-running 4` to allow up to four concurrent requests. When adjusting concurrency in **ENGINE_ARGS**, keep the other arguments. Increase concurrency only when you have memory to spare.

Separate additional arguments with spaces. Choose the model in **MODEL_SOURCE** and enter its name in **MODEL_NAME**. Leave service addresses, GPU selection, and networking to the base app.

| Argument | Purpose and scope | Example value |
| --- | --- | --- |
| `--max-context` | Set the context length in tokens. This takes precedence over `BASALT_MAX_CONTEXT` | `32768` |
| `--kv` | Choose a KV cache precision supported by your model. This takes precedence over `BASALT_KV` | `nvfp4` for Muse Glimmer 1.5 |
| `--max-running` | Set the maximum concurrent requests on models that support batching. Keep `1` to process one request at a time | `4` |
| `--spec` | Set to `0` to turn off speculative decoding on models that support this option | `0` |
| `--ple-io` | For DeepSeek or Hy4-flash, keep `direct` to read the n-gram table from SSD. Choose `ram` to keep the table in system memory for faster access, allowing enough RAM for the whole table | `direct` |

Before adding model-specific options, check your model's [Basalt guide](https://github.com/jesdga95/basalt/blob/main/docs/models/index.md). For the full parameter list, see the [Basalt 0.10.0 configuration reference](https://github.com/jesdga95/basalt/blob/v0.10.0/docs/configuration/index.md).

## Learn more

- [Connect AI apps through Olares Router](olares-router.md#get-connection-details-from-router): Get the connection details for your AI client.
- [Troubleshoot model or engine readiness](/manual/help/ts-model-engine-not-ready.md): Find out why a model has not become ready.
- [How to read Qwen model names](https://www.olares.com/blog/qwen-model-names-explained/): Learn what parameter counts and labels such as `35B-A3B`, `Flash-Next`, and `Thinking` mean.
- [Muse Glimmer 1.5 in Basalt](https://github.com/jesdga95/basalt/blob/main/docs/models/museglimmer.md): Check supported context, KV cache formats, image input, and reasoning levels.
- [How to use Strata Engine Base on Olares](https://www.olares.com/blog/how-to-use-strata-olares/): Set up Inkling 2 Mini, chat in Strata UI, and connect Cline through Router.
