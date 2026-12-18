---
outline: [2, 3]
description: 在 Olares 上使用 ACE Music 本地生成歌曲，改编原声版本，编辑曲谱，并导出音频文件。
head:
  - - meta
    - name: keywords
      content: Olares, ACE Music, ACE Music V1 Flash, AI 音乐, 本地音乐生成, 原声改编, 曲谱编辑
app_version: "0.3.6"
doc_version: "1.0"
doc_updated: "2026-12-18"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/ace-music.md)为准。
:::

# 使用 ACE Music 生成和改编音乐

ACE Music 在 Olares 上本地运行，使用 ACE Music V1 Flash 模型，根据文字描述和歌词生成歌曲。你可以指定乐器、人声风格和情绪，并在歌曲生成的同时开始试听。

本文将带你创作一首约一分钟的合成器流行歌曲，再用它的曲谱改编出原声民谣版本。两个版本都会保存在 Olares 上的曲库中，方便你对比试听并下载喜欢的作品。

## 学习目标

通过本文，你将学会：

- 安装 ACE Music，并确认模型已就绪。
- 生成带有人声和可编辑曲谱的歌曲。
- 保留旋律与和弦，改变歌曲的编曲。
- 复用风格描述，尝试不同的旋律。
- 编辑曲谱、管理歌曲并导出音频。

## 前提条件

- Olares 1.12.8 或更高版本。
- 配备 NVIDIA GPU 的 amd64（x86-64）设备，至少有 23 GiB 可用显存。
- 至少 2 核 CPU 和 16 GiB 内存。
- 至少 1 GiB 可用磁盘空间用于安装应用，另需预留 16.4 GB 空间存储模型文件。

## 安装 ACE Music

1. 打开应用市场，搜索 `ACE Music`。
2. 点击**获取**，然后点击**安装**，等待安装完成。
3. 从启动台打开 ACE Music。
4. 保持设备联网，等待页面顶部的状态变为 **Ready**。

:::info 首次启动
首次启动时，Model Console 会下载约 16.4 GB 的模型文件。同一台 Olares 设备上的所有用户共享这些文件。
:::

## 了解应用界面

![ACE Music 主界面，左侧为 Compose，中间为 Library，右侧为 Current song，底部为播放器](/images/manual/use-cases/ace-music-interface.png#bordered)

- **Compose**：输入歌曲描述和歌词，选择参考歌曲，调整生成设置。
- **Library**：查看已有歌曲，上传音频文件。
- **Current song**：查看所选歌曲的详细信息、歌词和曲谱，也可以在这里改编或下载歌曲。
- 底部播放器：暂停播放、切换歌曲或跳转到歌曲的其他位置。

## 生成第一首歌曲

先创作一首明快、怀旧的合成器流行歌曲，配上轻快的节奏、俏皮的人声和朗朗上口的副歌。

### 描述歌曲风格

在 **Compose** 的 **Description** 中描述你想听到的音乐。加入几个具体细节，能帮助模型理解你的创作意图。

| 要素 | 示例 |
| --- | --- |
| 音乐风格 | Synth-pop、indie folk、jazz |
| 人声 | Playful female vocals、warm male vocals |
| 乐器 | Retro synthesizers、acoustic guitar、piano |
| 情绪 | Nostalgic、dreamy、energetic |
| 节奏与速度 | Bouncy electronic drums、slow tempo |

输入以下描述：

```text
Bright, nostalgic synth-pop with bouncy electronic drums, a groovy synth bass, shimmering retro synthesizers, playful female vocals, and a catchy melodic chorus. Clean production with a light Y2K atmosphere.
```

### 输入歌词

将以下歌词粘贴到 **Lyrics** 中。每个段落标签单独占一行，分别用 `[Verse]`、`[Chorus]` 和 `[Outro]` 标记主歌、副歌和尾声。

```text
[Verse]
Silver lights across the street
Every corner has a beat
Running through the evening glow
Anywhere we want to go

[Chorus]
When the lights go green
We're somewhere in between
All the things we used to know
And the places we could go

[Outro]
Let the city fade away
We can keep this little day
```

你可以[调整歌曲描述和段落标签](https://github.com/ACE-Music/ACE-Music-V1-Flash/blob/main/docs/PROMPTING.md)，进一步控制演唱方式和歌曲结构。

### 选择生成模式和时长

**Lyrics** 下方的三种模式决定 ACE Music 生成哪些内容。

| 模式 | 适用场景 |
| --- | --- |
| **Audio** | 只生成音频，直接试听歌曲。 |
| **Score + audio** | 同时生成音频和曲谱，便于编辑或改编歌曲。 |
| **Score** | 先查看或编辑曲谱，再生成音频。 |

1. 选择 **Score + audio**。后面改编原声版本时会用到曲谱。
2. 开启 **Streaming**，在第一部分音频生成后开始试听。关闭此选项时，需要等整首歌曲生成完毕才能播放。
3. 展开 **Advanced settings**，设置时长。

   | 设置 | 值 | 说明 |
   | --- | --- | --- |
   | **Target length (s)** | `60` | 期望的歌曲时长，单位为秒。 |
   | **Maximum length (s)** | `90` | 歌曲时长上限，单位为秒。 |

4. 其他设置保持默认。

:::tip 为结尾留出时间
设置时长时，要为前奏、完整歌词和尾声留出时间。如果最后一句歌词被截断，可以尝试增大 **Target length (s)**。调整目标时长也可能改变旋律。
:::

### 生成并试听歌曲

点击 **Generate**。ACE Music 会先规划速度、调性、拍号和时长，再生成曲谱和音频。生成过程中，你可以在 **Current song** 中查看这些信息。

开启 **Streaming** 后，页面会显示 `59.2 s ready to play` 等提示，表示当前已有多少秒音频可供播放。使用底部播放器试听。

右上角状态变为 **Done** 时，歌曲生成完成，并保存在 **Library** 中。

## 改编为原声版本

以刚生成的合成器流行歌曲为参考，保留旋律与和弦，将电子编曲换成原声吉他、钢琴和更柔和的人声。

### 设置参考歌曲

1. 在 **Library** 中找到刚生成的歌曲。
2. 将它拖入 **Compose** 的 **Reference song** 区域。
3. 检查 **Lyrics** 中是否保留了原歌词。如果该字段为空且参考歌曲带有歌词，ACE Music 会自动填入。

由于前面选择了 **Score + audio**，这首歌已经包含曲谱。如果想先查看或编辑曲谱，在 **Library** 中选中歌曲，再点击 **Current song** 中的 **Make a cover**。

:::details 使用电脑上的音频文件

1. 点击 **Library** 中的 **Upload audio**，选择一个音频文件。
2. 选中上传的歌曲，点击 **Current song** 中的 **Make a cover**。ACE Music 会使用 [SheetSage2 将旋律与和弦转录为曲谱](https://github.com/ACE-Music/ACE-Music-V1-Flash/blob/main/docs/COVER.md)，这可能需要一些时间。
3. 如果歌曲尚未出现在 **Reference song** 中，将它从 **Library** 拖入该区域。
4. 等待出现 **Its score is ready** 提示，再输入新的编曲描述。如果需要人声，还需填写歌词。

SheetSage2 和 MERT-v2-FullSong 的模型权重采用 [CC BY-NC 4.0](https://creativecommons.org/licenses/by-nc/4.0/) 许可，仅限非商业用途。

:::

### 更换编曲风格

将 **Description** 替换为以下描述，保留原歌词。

```text
Warm acoustic indie folk with fingerpicked acoustic guitar, soft brushed drums, gentle piano, and intimate female vocals. A relaxed, nostalgic atmosphere with natural harmonies and a stripped-back acoustic arrangement.
```

### 生成改编版本

1. 确认 **Reference song** 中仍是刚生成的合成器流行歌曲。
2. 点击 **Generate**。
3. 改编完成后，在 **Library** 中切换两个版本，分别试听副歌的第一句，留意相同的人声旋律在不同乐器和演唱方式下的变化。

## 尝试其他创作方式

### 从提示词示例开始

ACE Music 内置了 200 个示例。开始创作新歌前，如果仍选有参考歌曲，点击它旁边的 **Remove**。

1. 点击 **Compose** 顶部的书本图标，打开提示词库。
2. 在 **Examples** 中按语言或风格筛选。
3. 选择一个示例，点击 **Use**。
4. 调整描述和歌词，点击 **Generate**。

要保存自己的描述和歌词，点击 **Compose** 中的书签图标。保存的提示词可以在 **Mine** 中找到。

### 生成纯音乐

1. 确认 **Reference song** 为空。
2. 在 **Description** 中加入 `instrumental`，并描述想要的音乐。例如：

   ```text
   A bright, playful instrumental synth-pop track with a nostalgic Y2K atmosphere. Bouncy electronic drums, groovy synth bass, sparkling retro synthesizers, and a catchy keyboard melody. Clean production with a gentle ending. No vocals or humming.
   ```

3. 将 **Lyrics** 留空。
4. 选择 **Audio**，设置时长，点击 **Generate**。

### 复用风格，尝试新旋律

使用 **Reuse inputs**，可以沿用风格描述生成不同的旋律。如果想保留原曲的旋律与和弦，请[改编为原声版本](#改编为原声版本)。

1. 在 **Library** 中选中最初生成的合成器流行歌曲。
2. 点击 **Current song** 中的 **Reuse inputs**，恢复歌曲描述、歌词和生成设置。
3. 确认 **Reference song** 为空。保留 **Description**，如果想换一套歌词，可以修改 **Lyrics**。
4. 在 **Advanced settings** 中，将 **Seed** 设为 `-1`，使用随机种子。
5. 点击 **Generate**。

要一次生成多个版本，使用 **Generate** 旁边的 **−** 和 **+** 调整生成数量。数量越多，通常需要等待越久。

## 编辑曲谱

在 **Library** 中选择一首通过 **Score + audio** 或 **Score** 模式生成的歌曲，展开 **Current song** 中的 **Score**，[查看和编辑曲谱](https://github.com/ACE-Music/ACE-Music-V1-Flash/blob/main/docs/APP.md#the-score)。

| 视图 | 显示内容 |
| --- | --- |
| **Roll** | 钢琴卷帘，显示每个音符的音高和时长。 |
| **Staff** | 使用五线谱显示旋律。 |
| **ABC** | 使用 ABC 记谱法表示曲谱，可直接编辑文本。 |

如果熟悉 ABC 记谱法，可以尝试修改几个音符。

1. 选择 **ABC**。
2. 编辑曲谱文本，点击 **Apply changes**。
3. 点击曲谱下方的播放按钮，单独试听曲谱中的音符。
4. 点击 **Generate audio**，根据修改后的曲谱生成新的音频。

## 试听和管理歌曲

### 试听歌曲

在 **Library** 中选择歌曲，使用底部播放器播放或暂停、后退 10 秒，或切换到上一首、下一首歌曲。

### 整理曲库

你可以在 **Library** 中按标题、描述、歌词或种子搜索歌曲，使用工作区区分项目，使用播放列表归类作品。

为了区分两个版本，点击 **Current song** 中的歌曲标题，分别加入 `Synth-pop` 或 `Acoustic` 等标记。点击 **Change artwork** 可以更换封面图。

### 下载歌曲

1. 在 **Library** 中选择歌曲。
2. 在 **Current song** 的 **Download** 旁选择音频格式。
3. 点击 **Download**，将文件保存到电脑。

| 格式 | 适用场景 |
| --- | --- |
| FLAC | 保存无损音频。 |
| MP3（320 kbps） | 日常试听或分享，文件较小。 |
| WAV（24-bit） | 导入音频软件，继续编辑或混音。 |

## 了解更多

- [ACE Music V1 Flash 官方项目](https://github.com/ACE-Music/ACE-Music-V1-Flash)
- [ACE Music 应用指南](https://github.com/ACE-Music/ACE-Music-V1-Flash/blob/main/docs/APP.md)
