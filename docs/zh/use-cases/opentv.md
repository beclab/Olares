---
outline: [2, 3]
description: 在 Olares 上使用 OpenTV 和本地 AI 模型制作一部包含三个镜头的科幻短片，剪辑画面、同步旁白并导出视频。
head:
  - - meta
    - name: keywords
      content: "Olares, OpenTV, AI, 视频制作, 无限画布, 短剧, 漫剧, 本地模型, Olares Router, FFmpeg"
app_version: "0.0.15"
doc_version: "1.1"
doc_updated: "2026-12-24"
---

# 使用 OpenTV 在 Olares 上制作 AI 视频

本教程以宇航员穿越红色沙漠为例，带你制作一部科幻短片。你将用一段提示词设计三个镜头，生成图像和视频片段，添加英文旁白，再把素材剪成约 12 秒的短片并导出。

OpenTV 已自动连接 Olares Router。你可以全程使用本地模型，无需在 OpenTV 中填写 API 地址或密钥。

## 学习目标

通过本指南，你将学会：

- 在 Olares 上安装并打开 OpenTV。
- 在 OpenTV 中确认或切换 Olares Router 提供的本地多模态模型。
- 通过自然语言或内置模板在无限画布上生成多镜头视频工作流。
- 使用内置多轨视频编辑器调整画面比例、预览成片并导出本地视频。
- 按需为 Lares 等其他 Olares 应用配置 OpenTV MCP 访问令牌。

## 前置条件

- 使用 amd64 架构的设备，运行 Olares 1.12.7 或更高版本。
- 已安装 Olares Router 1.0.0 或更高版本，并配置了支持工具调用的对话模型。
- 制作这部短片还需要能通过 Router 调用的图像生成、视频生成和语音合成（TTS）模型。

本例使用 [H3 Image](h3-image.md) 和 [MiniMax H3](minimax-h3.md) 在本地生成图像和视频。安装这两个应用需要 Olares 1.12.8 或更高版本、管理员账号和受支持的 NVIDIA 显卡。每个应用申请 22 GiB 显存。安装前，请查看对应教程中的内存和存储空间要求。

## 安装 OpenTV

1. 打开应用市场，搜索 `OpenTV`。
2. 点击 **获取**，然后点击 **安装**，等待安装完成。

安装完成后，在启动台点击 OpenTV 图标打开工作台。

## 确认本地模型配置

1. 从启动台打开 Router。如果使用默认对话模型，进入 **Default models**，确认 `default-chat` 一行显示 **Callable**。如需修改默认模型，参考[选择系统默认名](olares-router.md#选择系统默认名)。
2. 在 OpenTV 中点击左下角的设置图标，选择 **Default Agent & models**。
3. 在 **Default multimodal models** 下，依次打开各个下拉列表，为每项任务选择可用模型。下表仅列出一些示例。Router 显示的模型标识可能与应用市场中的名称不同。

| 模型类型 | 用途 | 本地模型示例 |
| :--- | :--- | :--- |
| **Text & script model** | 规划分镜、安排生成任务 | Qwen4-35B-A3B 或 [Glimmer 1.5 NVFP4 (Basalt)](https://www.olares.com/market/app/market.olares/basaltmuseglimmer15nvfp4) |
| **Image generation model** | 角色设定、场景参考与分镜关键帧 | `H3 Image` |
| **Video generation model** | 根据关键帧生成视频片段 | `MiniMax H3` |
| **Audio & voice model** | 旁白配音与角色对话合成 | [Qwen3-TTS](qwen3-tts.md) |

![默认多模态模型设置中的四个模型选择框](/images/manual/use-cases/opentv-model-settings.png#bordered)

:::tip 兼容云端模型
如果为某个节点选择云端模型，OpenTV 会通过 Router 将该节点的输入发送给云端服务商。若希望全程在本地处理，请在运行前检查每个节点所选的模型。
:::

## 使用 OpenTV 创作视频

### 用提示词在画布上制作短片

1. 在 **Create** 首页的输入框底部选择本地对话模型。

   ![首页的提示词输入框和对话模型选择器](/images/manual/use-cases/opentv-create.png#bordered)
2. 粘贴下面的提示词，点击箭头按钮创建项目。你也可以替换故事场景和每个镜头中的动作，创作自己的短片。

   ```text
   Create a 12-second 16:9 cinematic sci-fi short film with 3 shots and an English voiceover. A lone astronaut stands on a misty red desert planet at dusk, holding a glowing glass lantern as a massive ringed planet rises on the horizon. Shot 1: wide establishing shot of the red canyon and rising ringed planet with drifting dust. Shot 2: close-up of the astronaut's visor reflecting the warm lantern light. Shot 3: slow pull-back as the astronaut walks toward a distant beacon on the ridge. Calm, atmospheric narration in English.
   ```

3. 查看智能体的执行进度。如果使用 **Step-by-step** 模式，请逐项查看请求并确认要执行的操作。如果画布上只有一个尚未运行的 **AI Director** 节点，且其中已有你的提示词，点击 **Build Workflow** 创建分镜节点。
4. 检查画布上是否有三个镜头和一段旁白。如果素材正在生成，等待任务完成。如果工作流已建好，但各节点尚未生成素材，点击底部工具栏的 **Run All**，根据提示确认操作。
5. 逐一播放三个视频片段，试听旁白。如果只需修改一个镜头，打开对应节点，单独重新生成该片段。

![三个镜头和英文旁白连接到最终合成节点](/images/manual/use-cases/opentv-canvas-workflow.png#bordered)

每次生成的画布布局可能有所不同。在这个示例中，三个视频片段和一段旁白都连接到 **Final Stitch** 节点。

### 使用内置模板快速开始

如果已生成宇航员短片的素材，请直接[剪辑并导出](#在多轨编辑器中剪辑并导出)。如果想用现成的分镜结构创建另一个项目，可以从模板开始。[官方模板库](https://open-design.ai/zh/templates/tv/)提供了更多示例。

1. 在首页向下滚动至 **Featured templates** 区域，按分类筛选 **Short Drama**、**Motion Comic**、**Commercial** 或 **Workflows**。
2. 将鼠标悬停在任意模板卡片上，点击 **Use template**。
3. 在画布上修改故事或角色的提示词，检查所选模型，然后点击 **Run All** 生成视频片段。

### 在多轨编辑器中剪辑并导出

当所有视频镜头与配音节点生成完成后，可以在内置的多轨视频编辑器中完成最终合成。

1. 双击画布上的剪辑节点。本例中，该节点名为 **Final Stitch**。
2. 在顶部工具栏选择 **16:9** 画面比例和 **720P** 分辨率。
3. 查看时间轴上的视频轨 **V1 Video** 和旁白轨 **A1 Voiceover**。下图中视频总长约 15.5 秒，旁白长 10.9 秒。提示词里的时长只是目标，实际生成的片段可能更长。
4. 依次选中 **V1 Video** 上的三个片段，在右侧面板中将每段的 **Clip Duration** 调至约 4 秒。如果片段之间出现空隙，点击 **Close Gaps**。确认时间轴总长约为 12 秒。
5. 点击 **Preview Cut** 预览，确认画面结束前能听完最后一句旁白。按需调整片段时长，再点击右上角的 **Download Video**。

![剪辑前的视频时间轴、旁白轨和片段时长设置](/images/manual/use-cases/opentv-video-editor.png#bordered)

打开下载的视频，检查画面和声音。你也可以在文件管理的 `Home/OpenTV` 目录中查看项目和导出文件。

## 可选：为 MCP 内部入口配置访问令牌

OpenTV 提供内部隐藏入口 **OpenTV MCP**（路径为 `/mcp`），可供 Lares 等同集群内的其他应用调用，用于通过 Agent 自动编排视频画布。网页入口不提供 `/mcp` 路径。

如果 `OPENTV_MCP_TOKEN` 留空，能访问该内部入口的应用均可免认证调用 MCP。要启用令牌校验，请按以下步骤操作。

1. 在 Olares 中进入 **设置** > **应用** > **OpenTV** > **环境变量**。
2. 将 `OPENTV_MCP_TOKEN` 设为长度为 24–128 个字符的随机令牌。仅可使用英文字母、数字和 `.`、`_`、`~`、`-`。保存后等待 OpenTV 重启。
3. 在每个调用方配置请求头 `Authorization: Bearer <OPENTV_MCP_TOKEN>`，将 `<OPENTV_MCP_TOKEN>` 替换为刚保存的令牌。每次请求 `/mcp` 时都要携带该请求头。

## 常见问题

### 画布中的视频或配音节点无法运行

#### 原因

OpenTV 默认按节点类型调用对应模态的模型。如果 Olares Router 中仅配置了对话模型，而未安装或未启用生图、生视频或 TTS 模型，对应的媒体节点将无法执行。

#### 解决方法

1. 在应用市场安装所需的本地模型（如 H3 Image、MiniMax H3、Qwen3-TTS），或[在 Olares Router 中添加云端模型](olares-router.md#使用云端模型)。
2. 在 OpenTV 中进入 **Settings** > **Default Agent & models**，为对应模态重新选择可用模型后，回到画布重新运行该节点。

### 对话模型在生成多个镜头时中途停止

#### 原因

查看工具调用记录中是否有参数格式错误或达到输出长度上限的提示。这些错误可能中断包含多个镜头或连续工具调用的工作流。

#### 解决方法

1. 将任务拆开，每次只生成一到两个镜头，或从首页选择内置模板开始创作。
2. 在 **Settings** > **Default Agent & models** 中选择支持工具调用的对话模型。重试前，检查当前项目中所选的模型。

## 了解更多

- [OpenTV 官网](https://open-design.ai/zh/open-tv/)：查看视频创作流程和示例。
- [H3 Image](h3-image.md)：在本地生成和编辑分镜关键帧。
- [MiniMax H3](minimax-h3.md)：通过文字与首尾帧在本地生成有声视频片段。
- [文件管理](../manual/olares/files/index.md)：浏览、整理和分享保存在 `Home/OpenTV` 下的导出视频。
