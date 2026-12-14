---
outline: [2, 3]
description: 学习如何在 Olares 上使用 Whisper-WebUI 进行语音转文字转录、字幕生成、实时录音、字幕翻译和人声分离，支持 96 种语言。
head:
  - - meta
    - name: keywords
      content: Olares, Whisper-WebUI, speech to text, transcription, subtitles, AI, self-hosted, vocal separation
app_version: "1.1.24"
doc_version: "1.2"
doc_updated: "2026-12-14"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/whisper-webui.md)为准。
:::

# 使用 Whisper-WebUI 转录音频和视频

在 Olares 上使用 Whisper-WebUI，可以将音频和视频转为文字或带时间戳的字幕。你可以上传文件、粘贴 YouTube 链接，也可以直接在浏览器中录音。

## 学习目标

- [安装并设置 Whisper-WebUI](#安装并设置-whisper-webui)。
- [转录音频和视频](#转录音频和视频)，并在转录结果中[区分不同说话人](#识别多说话人音频中的说话人)。
- [翻译已有字幕](#翻译字幕)或[分离人声和背景音乐](#分离人声和背景音乐)。
- 如果模型长时间未加载完成，[检查模型下载情况](#检查已下载的模型)。

## 前提条件

即使不使用说话人分离功能，Whisper-WebUI V3 也会在初始化时自动下载以下两个模型。

1. 登录用于创建令牌的 Hugging Face 账号，分别在两个模型页面同意使用条款。
   - [pyannote/speaker-diarization-3.1](https://huggingface.co/pyannote/speaker-diarization-3.1)
   - [pyannote/segmentation-3.0](https://huggingface.co/pyannote/segmentation-3.0)
2. <!--@include: ../reusables/hugging-face-token.md#system-token-prerequisite-->

## 安装并设置 Whisper-WebUI

1. 打开应用市场，搜索“Whisper-WebUI”。

   ![应用市场中的 Whisper-WebUI](/images/manual/use-cases/whisper-webui.png#bordered){width=80%}

2. 如果页面显示**获取**，先点击该按钮。点击**安装**，等待安装完成。

3. 从启动台打开 **Whisper WebUI**。

   初始化期间，Whisper-WebUI 会自动下载默认转录模型 `large-v2` 和两个 pyannote 模型。

看到 **File** 选项卡后，即可[转录本地文件](#转录本地文件)。

![Whisper-WebUI 转录界面](/images/manual/use-cases/whisper-webui-interface.png#bordered)

如果初始化期间 **Status** 页面显示 **Failed**，请[查看下载错误并排查](#打开应用后提示模型访问受限)。

## 转录音频和视频

首次转录时，建议使用 `large-v2` 模型并选择 **Automatic Detection** 自动检测语言。需要纯文本时选择 **TXT**，需要带时间戳的字幕时选择 **SRT**。

### 转录本地文件

1. 打开 **File** 选项卡，上传音频或视频文件。文件大小上限为 500 MB。
2. 选择[转录模型](#选择转录模型)、语言（**Language**）和[输出格式](#选择输出格式)。如果音频较短，手动指定语言有助于提高准确率。
3. 根据需要[调整转录过滤器](#可选转录过滤器)。
4. 点击 **GENERATE SUBTITLE FILE**，完成后在转录文本下方下载文件。

![本地文件转录结果](/images/manual/use-cases/whisper-webui-file-result.png#bordered){width=90%}

### 转录 YouTube 视频

1. 打开 **Youtube** 选项卡，粘贴视频链接。成功获取视频信息后，Whisper-WebUI 会显示缩略图、标题和简介。

   ![输入 YouTube 视频链接](/images/manual/use-cases/whisper-webui-youtube-input.png#bordered){width=90%}

2. 设置 **Model**、**Language** 和 **File Format**，根据需要[调整转录过滤器](#可选转录过滤器)。
3. 点击 **GENERATE SUBTITLE FILE**。

![YouTube 视频转录结果](/images/manual/use-cases/whisper-webui-youtube-result.png#bordered){width=90%}

如果 Whisper-WebUI 无法访问视频，请检查网络连接。YouTube 也可能会阻止自动下载。

### 使用麦克风录音并转录

1. 打开 **Mic** 选项卡，允许浏览器使用麦克风。录音需要通过 HTTPS 或 localhost 访问应用。
2. 点击录音按钮。录音时可以随时暂停和继续。

   ![使用麦克风录音](/images/manual/use-cases/whisper-webui-mic-recording.png#bordered){width=90%}

3. 点击 **Stop** 停止录音，然后试听或裁剪音频。

   ![试听麦克风录音](/images/manual/use-cases/whisper-webui-mic-recorded.png#bordered){width=90%}

4. 设置 **Model**、**Language** 和 **File Format**，根据需要[调整转录过滤器](#可选转录过滤器)。
5. 点击 **GENERATE SUBTITLE FILE**。

### 查找输出文件

你可以在转录时使用的选项卡中下载结果。如果有权访问应用数据，也可以在文件管理器中打开**应用** > **数据**，进入 `whisperwebuiv3/outputs` 目录。在 [Whisper Terminal](#检查已下载的模型) 中，对应路径为 `/Whisper-WebUI/outputs`。

## 转录设置 {#了解基础知识}

### 选择输出格式

根据转录结果的用途选择输出格式。

| 格式 | 适用场景 |
|:--|:--|
| SRT | 在视频播放器或编辑器中使用字幕。 |
| WebVTT | 在网页或浏览器中播放带字幕的视频。 |
| TXT | 获取不带时间戳的纯文本。 |
| LRC | 在音乐播放器中同步显示歌词。 |

### 选择转录模型

Whisper-WebUI 会在初始化时下载 `large-v2`。首次选择其他模型时，请等待模型下载完成。

| 需求 | 推荐模型 | 说明 |
| :--- | :--- | :--- |
| 加快转录速度 | `small` 或 `medium` | 适合大型模型处理较慢的情况，准确率可能略低。 |
| 尽量减少资源占用 | `tiny` 或 `base` | 适合快速测试或简单音频，准确率有限。 |
| 提高准确率 | `large-v3` | 更适合复杂、嘈杂或非英语音频，资源占用较高。 |
| 加快大型模型的转录速度 | `large-v3-turbo` | 比 `large-v3` 更快，准确率可能略低。 |
| 仅转录英语 | 名称以 `.en` 结尾的模型 | 仅适用于英语音频。 |

### 可选转录过滤器

在 **File**、**Youtube** 或 **Mic** 选项卡中，点击 **GENERATE SUBTITLE FILE** 前可以展开相应面板，调整以下设置。

#### 在转录前移除背景音乐

如果背景音乐盖过人声，展开 **Background Music Remover Filter**，勾选 **Enable Background Music Remover Filter**。首次使用时可以保留默认模型和分段大小。

Whisper-WebUI 会转录分离出的人声。如需分别保存人声和伴奏，请使用 [BGM Separation](#分离人声和背景音乐)。

#### 使用 VAD 检测语音片段

语音活动检测（VAD）可以跳过录音中的静音片段。展开 **Voice Detection Filter**，勾选 **Enable Silero VAD Filter**。

开启 **Batched Inference (WhisperX-style)** 后，Whisper-WebUI 会自动检测语音。如需自定义 VAD 设置，请先关闭该选项。

#### 识别多说话人音频中的说话人

转录访谈或会议录音时，可以使用说话人分离功能标记每个人的发言。

1. 展开 **Diarization**，勾选 **Enable Diarization**。
2. 如果已按[前提条件](#前提条件)配置系统令牌，将 **HuggingFace Token** 留空。
3. 点击 **GENERATE SUBTITLE FILE**。

转录结果中会显示 `SPEAKER_00`、`SPEAKER_01` 等标签。如果没有标签，或所有人的标签都相同，请[检查说话人分离设置](#为什么说话人分离会失败)。

## 使用独立工具

### 翻译字幕

打开 **T2T Translation**，上传已有的字幕文件。如需在本地翻译，选择 **NLLB**。如果已有 DeepL API 密钥，也可以选择 **DeepL API**。

<Tabs>
<template #使用-NLLB-翻译>

首次使用时，Whisper-WebUI 会下载所选的 NLLB 模型，可能需要几分钟。

1. 在 **NLLB** 下选择翻译模型。

   ![选择 NLLB 翻译模型](/images/manual/use-cases/whisper-webui-t2t-model.png#bordered){width=90%}

2. 设置源语言（**Source Language**）和目标语言（**Target Language**）。
3. 点击 **TRANSLATE SUBTITLE FILE**。

</template>

<template #使用-DeepL-API-翻译>

1. 在 **DeepL API** 下填入 **DeepL API key**。
2. 如果订阅了 DeepL Pro，勾选 **Pro account**。
3. 设置源语言（**Source Language**）和目标语言（**Target Language**）。
4. 点击 **TRANSLATE SUBTITLE FILE**。

</template>

</Tabs>

翻译完成后，可以预览并下载字幕文件。

### 分离人声和背景音乐

**BGM Separation** 可以将音频拆分为人声和伴奏两条音轨。此工具仅分离音轨，不生成转录文本。

1. 打开 **BGM Separation** 选项卡。
2. 上传要处理的音频文件。
3. 根据硬件配置，在 **Device** 下选择处理设备。
4. 在 **Model** 下选择分离模型。
5. 点击 **SEPARATE BACKGROUND MUSIC**。

![分离人声和背景音乐的结果](/images/manual/use-cases/whisper-webui-bgm-result.png#bordered){width=90%}

完成后可以分别预览和下载两条音轨。也可以在[输出目录](#查找输出文件)下的 `UVR/instrumental` 和 `UVR/vocals` 中查找伴奏和人声文件。

## 在 Whisper Terminal 中管理模型下载 {#高级-从终端管理模型下载}

### 检查已下载的模型

从启动台打开 **Whisper Terminal**，运行以下命令，列出模型目录和符号链接。

```bash
find /Whisper-WebUI/models -maxdepth 3 \( -type d -o -type l \)
```

部分目录是指向共享缓存的符号链接。仅凭目录或链接无法确认下载是否完成。

如需查看某类模型，请运行对应的命令。

```bash
# Whisper 转录模型
ls -la /Whisper-WebUI/models/Whisper/faster-whisper/

# NLLB 翻译模型
ls -la /Whisper-WebUI/models/NLLB/

# UVR 背景音乐分离模型
ls -la /Whisper-WebUI/models/UVR/MDX_Net_Models/

# 说话人分离模型
ls -la /Whisper-WebUI/models/Diarization/
```

### 手动下载模型

如果自动下载超时，请打开 **Whisper Terminal**。下载受限模型前，请先[申请访问权限](../manual/olares/market/hugging-face-access.md#申请受限模型的访问权限)，再运行 `hf auth whoami` 核对账号。如果未登录或账号不符，请管理员检查[系统令牌](#前提条件)。环境变量 `HF_TOKEN` 的优先级高于 `hf auth login` 保存的凭据。

运行以下命令下载公开的 `large-v3` 模型。如需下载其他 faster-whisper 模型，请替换仓库名称。

```bash
hf download Systran/faster-whisper-large-v3 \
  --cache-dir /Whisper-WebUI/models/Whisper/faster-whisper
```

下载完成后，刷新 Whisper-WebUI，在模型列表中选择该模型。

## 常见问题

### 打开应用后提示模型访问受限

在 **Status** 页查看 **Diagnostics** 下的 **Last error**。Whisper-WebUI 会在初始化期间下载这三个模型。即使页面显示的是 `Systran/faster-whisper-large-v2`，`HuggingFace repository is gated` 也可能指其中一个 pyannote 模型。

1. 请管理员确认系统令牌所属的账号有权访问[两个 pyannote 模型](#前提条件)。
2. 检查 `OLARES_SYSTEM_HUGGINGFACE_TOKEN` 中的令牌能否读取这两个仓库。如有需要，请用该账号[配置只读令牌](../manual/olares/market/hugging-face-access.md#创建只读令牌)。
3. 返回 **Status** 页，点击 **Retry**。

如果提示下载超时，请检查网络连接，再点击 **Retry**。

### 为什么说话人分离会失败？

| 现象 | 处理方法 |
| --- | --- |
| 只有关闭说话人分离功能才能正常转录。 | 查看应用日志。如果提示 `repository is gated`，请[核对模型访问权限](#前提条件)。如果提示无法写入缓存，请管理员检查报错中所列目录的写入权限。 |
| 转录结果中没有说话人标签。 | 在 **Diarization** 中勾选 **Enable Diarization**，再重新转录。 |
| 多人的发言合并成一条字幕，只有一个说话人标签。 | 尝试关闭 **Batched Inference (WhisperX-style)** 和 **Segment Merging**，开启 **Word Timestamps**，再重新转录。 |

### 为什么 T2T Translation 使用 NLLB 时会失败？

下载中断可能导致模型文件不完整。请检查网络连接，再重新选择模型。如果仍然失败，请在 **Whisper Terminal** 中[检查 NLLB 模型目录](#检查已下载的模型)。

### 为什么切换到更大的模型后任务会失败？

等待模型下载完成后重试。如果任务仍然失败，请尝试较小的模型，或在显存切分模式下为 Whisper-WebUI [分配更多显存](/zh/manual/olares/settings/gpu-resource.md#恢复应用并分配资源)。

## 了解更多

[开始使用 Open WebUI](openwebui.md)。
