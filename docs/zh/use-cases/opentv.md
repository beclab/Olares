---
outline: [2, 3]
description: 在 Olares 上部署 OpenTV，结合 Olares Router 的本地多模态模型，在无限画布上完成分镜、生图、生视频、配音与多轨剪辑导出。
head:
  - - meta
    - name: keywords
      content: "Olares, OpenTV, AI, 视频制作, 无限画布, 短剧, 漫剧, 本地模型, Olares Router, FFmpeg"
app_version: "0.0.15"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/opentv.md)为准。
:::

# 使用 OpenTV 在 Olares 上制作 AI 视频

OpenTV 是一款面向短剧、漫剧与创意短片的开源 AI 视频工作室。你可以在无限画布上通过自然语言完成剧本拆镜、关键帧生图、图生视频与语音配音，再使用内置多轨编辑器与 FFmpeg 在本地合成导出成品视频。

在 Olares 上，OpenTV 已预配置 Olares Router 作为 OpenAI 兼容模型提供商，并内置官方模板。你可以直接调用本地部署的文本、图像、视频与语音模型完成全流程创作，无需依赖云端服务。本文以 Olares Router 本地全模态模型组合为例，演示从安装到导出成片的完整流程。

## 学习目标

通过本指南，你将学会：

- 在 Olares 上安装并打开 OpenTV。
- 在 OpenTV 中确认或切换 Olares Router 提供的本地多模态模型。
- 通过自然语言或内置模板在无限画布上生成多镜头视频工作流。
- 使用内置多轨视频编辑器调整画面比例、预览成片并导出本地视频。
- 按需为 Lares 等其他 Olares 应用配置 OpenTV MCP 访问令牌。

## 前置条件

- Olares 系统版本为 1.12.7 或更高版本。
- 已安装 Olares Router，并至少配置一个可用的对话模型。
- 已从应用市场安装对应类型的本地模型并在 Olares Router 中启用，例如图像模型 H3 Image、视频模型 MiniMax H3 与语音模型 Qwen3-TTS。

## 安装 OpenTV

1. 打开应用市场，搜索 `OpenTV`。
2. 点击 **获取**，然后点击 **安装**，等待安装完成。

安装完成后，在启动台点击 OpenTV 图标打开工作台。

## 确认本地模型配置

OpenTV 在 Olares 上已自动对接 Olares Router，无需手动填写 API 地址或密钥。你从应用市场安装或在 Olares Router 中添加的模型会自动同步到 OpenTV。

1. 打开 OpenTV 后，点击界面左下角的设置图标进入 **Settings**。
2. 在左侧导航栏点击 **Default Agent & models**。
3. 在 **Default multimodal models** 区域，确认四类默认模型已指向你的 Olares Router 模型。

| 模型类型 | 用途 | 本地模型示例 |
| :--- | :--- | :--- |
| **Text & script model** | 剧本规划、镜头拆解与 AI 导演编排 | `Qwen4-35B-A3B` 或 `Glimmer 1.5` |
| **Image generation model** | 角色设定、场景参考与分镜关键帧 | `H3 Image` |
| **Video generation model** | 图生视频与镜头动态生成 | `MiniMax H3` |
| **Audio & voice model** | 旁白配音与角色对话合成 | `Qwen3-TTS` |

:::tip 兼容云端模型
如果你也在 Olares Router 中配置了云端 API 提供商，这些云端模型同样会出现在下拉列表中。你可以按节点随时混合使用本地模型与云端模型。
:::

## 使用 OpenTV 创作视频

### 用自然语言生成无限画布短片

1. 在 OpenTV 首页（**Create**）中央的输入框中，确认底部模型选择器已选中你的本地对话模型。
2. 输入你的视频创意并点击发送按钮。下面是一个可直接复用的 3 镜头科幻短片示例，你可以将场景、时长与旁白替换为自己的题材：

   ```text
   Create a 12-second 16:9 cinematic sci-fi short film with 3 shots and an English voiceover. A lone astronaut stands on a misty red desert planet at dusk, holding a glowing glass lantern as a massive ringed planet rises on the horizon. Shot 1: wide establishing shot of the red canyon and rising ringed planet with drifting dust. Shot 2: close-up of the astronaut's visor reflecting the warm lantern light. Shot 3: slow pull-back as the astronaut walks toward a distant beacon on the ridge. Calm, atmospheric narration in English.
   ```

3. 等待 AI 导演自动创建项目并编排画布节点。完成后，画布上会依次生成剧本拆解、关键帧图像、动态视频片段、语音旁白与最终合成（**Final Stitch**）节点。
4. 点击画布底部工具栏的 **Run All**，或者单独点击某个节点重新生成对应画面与音频。

![OpenTV infinite canvas workflow](/images/manual/use-cases/opentv-canvas-workflow.png#bordered)

:::info 生成耗时说明
视频与关键帧生成耗时取决于所选模型与本机算力。你可以在画布中实时查看每个节点的生成状态。已完成的节点会自动缓存，调整单个镜头时无需重跑整条工作流。
:::

### 使用内置模板快速开始

如果希望直接参考成熟的分镜结构，可以从首页底部的 **Featured templates** 开始。

1. 在首页向下滚动至 **Featured templates** 区域，按分类筛选 **Short Drama**、**Motion Comic**、**Commercial** 或 **Workflows**。
2. 将鼠标悬停在任意模板卡片上，点击 **Use template**。
3. 进入画布后，修改提示词节点中的故事设定或角色描述，再点击 **Run All** 生成新版本。

### 在多轨编辑器中剪辑并导出

当所有视频镜头与配音节点生成完成后，可以在内置的多轨视频编辑器中完成最终合成。

1. 在画布中点击 **Final Stitch** 节点，然后点击 **Open Video Editor**。
2. 在编辑器顶部工具栏选择成片比例（如 **16:9** 或 **9:16**）与分辨率（**720P** 或 **1080P**）。
3. 在底部时间轴中检查视频轨（**V1 Video**）与旁白轨（**A1 Voiceover**），可按需在右侧面板微调单段时长、倍速、音量与转场。
4. 点击 **Preview Cut** 预览整体效果，确认无误后点击右上角的 **Download Video** 导出视频。

![OpenTV multi-track video editor](/images/manual/use-cases/opentv-video-editor.png#bordered)

OpenTV 的项目工程与导出视频会自动保存在文件管理的 `Home/OpenTV` 目录下，应用设置与模型缓存保存在应用数据目录中。

## 可选：为 MCP 内部入口配置访问令牌

OpenTV 提供内部隐藏入口 **OpenTV MCP**（路径为 `/mcp`），可供 Lares 等同集群内的其他应用调用，用于通过 Agent 自动编排视频画布。网页入口不提供 `/mcp` 路径。

- 当 `OPENTV_MCP_TOKEN` 环境变量留空时，能够访问该内部入口的应用无需认证即可调用 MCP 服务。
- 若希望启用令牌校验，可按以下步骤配置：

1. 在 Olares 中进入 **设置** > **应用** > **OpenTV** > **环境变量**。
2. 为 `OPENTV_MCP_TOKEN` 填入自定义令牌并保存，等待 OpenTV 重启生效。
3. 启用后，所有发往 `/mcp` 的请求均须在请求头中携带 `Authorization: Bearer <OPENTV_MCP_TOKEN>`。

## 常见问题

### 画布中的视频或配音节点无法运行

#### 原因

OpenTV 默认按节点类型调用对应模态的模型。如果 Olares Router 中仅配置了对话模型，而未安装或未启用生图、生视频或 TTS 模型，对应的媒体节点将无法执行。

#### 解决方法

1. 在应用市场安装所需的本地模型（如 H3 Image、MiniMax H3、Qwen3-TTS），或在 Olares Router 中添加云端多媒体模型。
2. 在 OpenTV 中进入 **Settings** > **Default Agent & models**，为对应模态重新选择可用模型后，回到画布重新运行该节点。

### 本地小参数对话模型在复杂多镜头任务中中途停止

#### 原因

当画布包含较多镜头或复杂工具调用时，部分轻量或低精度量化模型可能出现工具参数格式异常或输出长度截断，导致编排提前结束。

#### 解决方法

1. 将提示词精简为 1–2 个镜头分步生成，或在画布中直接基于内置模板修改。
2. 在 **Settings** > **Default Agent & models** 中切换工具调用更稳定的对话模型，例如 `Qwen4-35B-A3B` 或 `Glimmer 1.5`。

## 了解更多

- [H3 Image](h3-image.md)：在本地生成和编辑分镜关键帧。
- [MiniMax H3](minimax-h3.md)：通过文字与首尾帧在本地生成有声视频片段。
- [文件管理](../manual/olares/files/index.md)：浏览、整理和分享保存在 `Home/OpenTV` 下的导出视频。
