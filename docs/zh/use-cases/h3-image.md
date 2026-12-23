---
outline: [2, 3]
description: 在 Olares 上安装 H3 Image，以台灯产品图为例，学习如何生成图片、调整配色、组合参考图、局部重绘、扩图和去除背景。
head:
  - - meta
    - name: keywords
      content: Olares, H3 Image, 本地图片生成, 产品图, 参考图, 局部重绘, 扩图, 去除背景
doc_version: "1.0"
doc_updated: "2026-12-01"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/h3-image.md)为准。
:::

# 使用 H3 Image 生成和编辑产品图

H3 Image 是 Olares 维护的图片创作应用。它在本地运行 MiniMax H3 Image 模型，可以根据文字生成图片，也可以修改已有图片。你可以把不同参考图中的元素组合到同一张图中，也可以只重绘选定区域、扩展画面或去除背景。

如果想让 AI 帮你润色提示词，可以通过 Router 接入对话模型。

## 学习目标

- 安装 H3 Image 并下载图片模型。
- 配置用于润色提示词的对话模型。
- 生成台灯产品图，更换灯罩颜色，将台灯放入桌面场景，并去除背景。
- 查找、复用和下载生成结果。

## 前提条件

- Olares 1.12.8 或更高版本，以及用于安装应用和配置模型的管理员账号。
- 应用支持的 NVIDIA GPU。安装包申请 22 GiB 显存和 8 GiB 系统内存。
- 足够的磁盘空间，用于存放应用、模型权重和生成的图片。默认的 W4A8 权重及配套文件下载量约为 29 GB。

## 安装应用并准备图片模型

1. 打开应用市场，搜索“H3 Image”。
2. 点击**获取**，再点击**安装**，等待安装完成。
3. 从启动台打开 H3 Image。首次启动时，应用会自动下载默认的 W4A8 模型及配套文件。下载完成后即可进入创作界面。
4. 进入 **Settings** > **Models**，确认 W4A8 显示 **Installed**。点击 **Open the Model Console** 可查看各个文件的下载进度。模型下载完成、生成服务就绪后，即可提交任务。

下面的示例使用 W4A8。如需尝试 INT8，请先在模型控制台的 **Model sets** 中下载 INT8，再在生成图片时进入 **Advanced settings** > **Precision**，选择 **INT8**。

:::tip W4A8 和 INT8
H3 Image 提供 W4A8 和 INT8 两种模型精度。默认使用 W4A8，首次下载量约为 29 GB，包含配套文件。模型控制台显示，可选的 INT8 模型下载量约为 49 GB。
:::

## 配置用于润色提示词的对话模型

你可以直接输入提示词来生成或编辑图片。如果想使用 **AI enhance** 润色提示词，请先通过 Router 接入对话模型。

本教程以 [Glimmer 1.5 NVFP4 (Basalt)](https://www.olares.com/market/app/market.olares/basaltmuseglimmer15nvfp4) 为例。如果 Router 中已有可用的对话模型，可直接从第 2 步开始。

1. 如需使用示例模型，请在应用市场安装 Glimmer 1.5 NVFP4 (Basalt)。打开该应用的模型控制台，等待 **Model** 显示 **Ready**、**Engine** 显示 **Running**。

   如需其他模型，可在应用市场安装对应的模型应用，或参考[通过引擎基座应用运行本地大模型](./llm-base-apps.md)。

2. 从启动台打开 Router，在 **Default models** 中为 `default-chat` 选择对话模型。
3. 返回 H3 Image，进入 **Settings** > **AI optimize**，点击 **Refresh** 重新加载 Router 中的模型。
4. 在 **Chat model** 下保留 **Router default (default-chat)** 即可跟随 Router 的默认设置。你也可以为 H3 Image 单独指定模型。确认所选模型可用。

   标有 **sees images** 的模型可以结合参考图改写提示词。纯文本模型只会根据输入的文字进行润色。如果为 H3 Image 指定了模型，之后更改 Router 的默认模型不会影响这一选择。

## 生成和编辑图片

先生成一张台灯产品图，再用它练习两种编辑操作：先给灯罩换色，再用原图将台灯放到另一张照片的书桌上。

### 根据文字生成图片

1. 在 H3 Image 左侧栏点击 **Apps**，选择 **Generate image**。将 **Reference images** 留空。
2. 在 **Prompt** 中输入下面的提示词，生成一张完整呈现台灯的产品图。

   ```text
   A catalog product photograph of one table lamp, matte forest-green hemispherical shade, slim brushed brass stem and circular brass base. Entire lamp centered on a light gray tabletop against a warm white wall. Soft light from the left, shadow to the right.
   ```

3. 如需润色，点击 **AI enhance**。生成图片前，先检查改写后的描述，调整不符合预期的细节。
4. 在 **Prompt** 输入框下方，将 **Aspect** 设为 **Auto · 1:1**，将 **Images** 设为 **1**。
5. 展开 **Advanced settings**，使用以下设置。

   | 设置 | 本例取值 | 说明 |
   | --- | --- | --- |
   | **Resolution** | 2K | H3 Image 的分辨率固定为 2K。 |
   | **Precision** | W4A8 · smaller | 保留默认值。如需使用 INT8，请先下载对应模型。 |
   | **Speed** | Quality priority | 根据文字生成图片时，此项固定为画质优先。 |
   | **Seed** | Random | 如需比较不同提示词的效果，可固定随机种子，让每次生成使用相同的起点。 |

6. 点击 **Generate**，等待生成完成。可在 **View queue** 中查看进度。
7. 在 **Image** 页面点击结果缩略图，确认整盏台灯都在画面内。

   ![生成的绿色台灯产品图](/images/manual/use-cases/h3-image-green-lamp.png#bordered)

### 用文字修改已有图片

将灯罩从深绿色改为砖红色，保留原图的构图和光照。

1. 打开刚生成的台灯图片，点击 **Edit**。这张照片会成为 **Generate image** 面板中的第一张参考图。
2. 在 **Prompt** 中写明要修改的部分和需要保留的细节。下面的提示词只将灯罩改为砖红色。

   ```text
   Change only the forest-green lampshade to matte brick red. Preserve the shade shape and highlights, brass stem and base, tabletop, framing, background and shadow direction.
   ```

3. 保留 **Aspect** 的 **Image 1** 设置，沿用原图的宽高比。将 **Images** 设为 **1**，点击 **Generate**。
4. 打开结果，对照原图检查灯罩颜色是否已改变、轮廓和阴影是否保留。

   ![灯罩改为砖红色后的台灯](/images/manual/use-cases/h3-image-recolor-lamp.png#bordered)

### 结合参考图创作新画面

准备一张书桌照片，将第一个示例中的绿色台灯放到这张照片的桌面上。

1. 在 **Generate image** 面板的 **Reference images** 中，先添加绿色台灯图，再添加书桌照片。最多可添加 10 张参考图，每张不超过 512 MB。
2. 输入下面的提示词。将两个方括号占位符分别替换为对应图片：在占位符所在位置输入 `@`，然后选择台灯图或书桌照片。

   ```text
   Place the table lamp from [lamp reference] on the desk in [desk reference]. Maintain the lamp's forest-green shade, slim brass stem, and round brass base. Ensure the lamp's size and perspective match the desk, with the base resting flat on the surface.
   ```

3. 将 **Aspect** 设为 **Image 1**，沿用第一张参考图的宽高比。
4. 将 **Images** 设为 **1**，点击 **Generate**。
5. 打开结果，对照参考图检查灯罩的轮廓，并确认底座平放在桌面上。

   ![绿色台灯与木质书桌合成后的场景](/images/manual/use-cases/h3-image-reference-composition.png#bordered)

### 局部重绘图片

使用 **Inpaint** 局部重绘，将灯罩表面改为拉丝铜材质。

1. 打开台灯图，点击 **Inpaint**。
2. 点击 **Paint mask**，用画笔涂满灯罩。让黄铜灯杆和背景留在蒙版之外。
3. 点击 **Done** 确认蒙版。
4. 在 **What should change?** 中输入下面的提示词。

   ```text
   Give the selected shade a brushed copper finish.
   ```

5. 点击 **Apply edit**。打开结果，检查灯罩边缘，确认铜质效果只覆盖选定区域。

   ![局部重绘后呈拉丝铜质感的灯罩](/images/manual/use-cases/h3-image-inpaint-shade.png#bordered)

### 扩展图片画幅

使用 **Extend** 可以向画面外延伸背景。本例向左延伸台灯旁的墙面，为标题留出空间。

1. 打开绿色台灯放在书桌上的那张图，点击 **Extend**。
2. 在画布上调整原图大小，并向右拖动原图，为左侧墙面留出空间。查看预览尺寸，确认扩展范围。
3. 点击 **Extend** 提交任务。扩图无需输入提示词。
4. 打开结果，检查新增区域是否已填满，以及墙面和阴影能否与原图边缘自然衔接。如果导出的图片出现灰边，请重新打开原图，缩小扩展范围后再试。

   ![向左扩展后的桌面场景](/images/manual/use-cases/h3-image-extend-desk.png#bordered)

### 去除图片背景

1. 打开图片，点击 **Remove background**。
2. 在输入面板中确认原图，再点击 **Remove background**。
3. 预览结果，检查细长的灯杆和底座是否保留完整。点击 **Download** 保存图片。

   ![去除背景后的台灯](/images/manual/use-cases/h3-image-remove-background.png#bordered)

### 基于结果继续创作

打开一张已生成的图片，即可使用图片下方的操作。

| 操作 | 用途 |
| --- | --- |
| **Use as reference** | 将当前图片添加为参考图，用于下一次合成。 |
| **Edit** | 根据文字描述修改当前图片。 |
| **Inpaint**、**Extend**、**Remove background** | 将当前图片直接带入局部重绘、扩图或去背景工具。这些工具也可以从 **Apps** 页面打开。 |
| **Generate variations** | 沿用提示词和生成设置，换用新的随机种子，生成其他版本。 |
| **Reuse settings** | 将提示词和生成设置带回输入面板，调整后再提交新任务。 |

## 查找和下载作品

**Image** 页面按任务展示生成结果。**Library** 集中保存你上传和生成的图片。

- 在 **Image** 页面，使用 **Search prompts** 按提示词查找任务。使用 **Filters** 可缩小查找范围。
- 在 **Library** 中浏览图片，选择一张即可预览或用于其他任务。
- 下载单张图片时，点击缩略图上的下载按钮，或打开图片后点击 **Download**。要下载某个任务的全部结果，在 **Image** 页面找到该任务卡片，点击卡片上的 **Download**。

## 整理和分享作品

使用项目将同一主题的生成图片和参考图放在一起。你可以邀请同一台 Olares 上的用户查看或编辑项目素材，并在项目结束后将其归档。本例将前面生成的台灯图整理到一个产品图项目中。

### 创建项目

1. 打开侧栏顶部的空间选择器，点击 **New project**。
2. 输入项目名称，例如 `Desk lamp product images`。
3. 在 **Who can open it** 下保留 **Invited people**，仅允许受邀成员访问项目。
4. 点击 **Create**。应用会切换到新项目。在该项目中生成的图片会保存在该项目中。

### 将已有图片移入项目

1. 切换到 **My space**，打开 **Library**，找到前面生成的砖红色台灯图。
2. 在图片卡片上，点击 **More** > **Share to project…**。
3. 选择 `Desk lamp product images`。
4. 切换到该项目，打开 **Library**，确认图片已移入。移入后，图片不再显示在 **My space** 的 **Library** 中。

### 分享项目

协作者必须已加入同一个 Olares 实例。如果 **设置** > **用户**中没有协作者，请管理员添加其已有的 Olares ID，并让协作者完成账号激活。

1. 切换到要分享的项目，点击侧栏中的 **Share**。
2. 保持选中 **Invited people**。
3. 输入协作者 Olares ID 中 `@` 前面的部分，并选择角色：

   | 角色 | 权限 |
   | --- | --- |
   | **View** | 查看和下载项目素材。 |
   | **Edit** | 查看、下载和添加项目素材；只能移动或删除自己添加的素材。 |
   | **Manage** | 查看、下载和添加项目素材；可移动或删除任何成员添加的素材，并管理项目设置和访问权限。 |

4. 点击 **Invite**，确认协作者出现在成员列表中，且角色正确。
5. 请协作者用自己的账号打开 **H3 Image**，在空间选择器中选择该项目，再打开 **Library** 查看图片。如果列表中没有该项目，请刷新页面。

项目创建者和拥有 **Manage** 权限的协作者可以在 **Share** 中修改成员角色，或点击成员姓名旁的 **Remove** 移除其访问权限。

### 重命名或归档项目

项目创建者和拥有 **Manage** 权限的协作者可以重命名、归档或恢复项目。

1. 切换到项目，打开空间选择器，选择 **Project settings**。
2. 根据需要执行以下操作：

   - **重命名**：修改 **Name**，点击 **Save**。
   - **归档**：点击 **Archive**。归档后项目变为只读，仍可查看和下载图片。
   - **恢复**：在空间选择器中展开 **Archived**，打开项目，再选择 **Project settings** > **Unarchive**。
   
## 常见问题

### 为什么无法点击 Generate？

根据文字生成图片时，需要先在 **Prompt** 中输入描述。如果是首次启动，请等待模型下载完成并进入创作界面。

### 任务显示 **Interrupted** 怎么办？

如果任务提示 ComfyUI 在任务完成前重启，请等待服务恢复，然后在该任务上点击 **Retry**。如需先调整输入内容，选择 **Edit and retry**。

### 编辑图片时如何保留原有构图？

将原图放在第一个参考图位置，把 **Aspect** 设为 **Image 1**。在提示词中说明要保留的构图细节。如果只需修改一小块区域，可以使用 **Inpaint**。

## 了解更多

- [通过引擎基座应用运行本地大模型](llm-base-apps.md)：准备用于润色提示词的其他本地对话模型。
- [Olares Router](olares-router.md)：管理 Olares 应用可用的模型。
