---
outline: [2, 3]
description: 在 Lares 对话中使用 Olares 上已安装的应用生成图片和视频。
head:
  - - meta
    - name: keywords
      content: Olares, Lares, Qwen Image 2.1, MiniMax H3, FastH3, AI 海报设计, 图生视频, 本地 AI
app_version: "0.27.8"
doc_version: "1.0"
doc_updated: "2026-12-14"
---

<script setup>
import { withBase } from 'vitepress'
</script>

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/lares-creative-studio.md)为准。
:::

# 使用 Lares 生成图片和视频

Olares Studio 应用在本地运行图片和视频生成，并将模型注册到 Router 的 **Creative** 分类下。在 Lares 中指定要使用的应用并描述创作需求，Lares 会调用对应模型并在对话中返回结果。可用模型取决于你已安装并准备就绪的应用。

本教程使用 Qwen Image 2.1 设计一张植物展览海报，再将该海报作为首帧，用 MiniMax H3 生成一段短视频。你也可以对 Olares 上安装的其他 Studio 应用使用相同的工作流，例如 H3 Image 和 FastH3。

## 学习目标

通过本指南，你将学会：

- 检查 Lares 在 Olares 上可用的图片和视频模型。
- 使用 Qwen Image 2.1 生成海报，并在同一对话中用 MiniMax H3 将其制作成动画。

## 前提条件

- Olares 1.12.8 或更高版本。
- 已从 Market 安装 [Lares](lares.md) 和 [Router](olares-router.md)。已有安装请更新到最新版本。
- 已从 Market 安装 [Glimmer 1.5 NVFP4 (Basalt)](https://www.olares.com/market/app/market.olares/basaltmuseglimmer15nvfp4)，且模型下载完成。
- 已从 Market 安装 Studio 应用，且模型下载完成。本指南使用 [Qwen Image 2.1](qwen-image-2.1.md) 和 [MiniMax H3](minimax-h3.md)。

:::warning 一次只运行一个任务
在 Olares One 等单 GPU 设备上，请等待当前对话回复或生成任务完成后再启动下一个任务。并发工作负载可能超出可用 GPU 显存，导致模型无响应。
:::

## 检查 Lares 可用的模型

1. 打开 Lares，选择 **Glimmer 1.5 NVFP4 (Basalt)**，并确认权限级别。

   ![Lares 对话界面](/images/manual/use-cases/lares2.png#bordered)

2. 询问 Lares 当前可用的图片和视频生成模型：

   ```text
   What image and video generation models are available through Router?
   ```

3. 查看可用模型，然后描述你想创作的内容。如果需要使用特定的 Studio 应用，请在提示词中写明应用名称。否则，让 Lares 根据需求和可用模型进行选择。

## 生成图片

本示例使用 Qwen Image 2.1 制作一张植物展览海报。

1. 在 Lares 对话中描述照片画面和排版布局。

   ```text
   Use Qwen Image 2.1 to create a high-end modern graphic design exhibition poster on warm off-white textured cotton paper. In the center is a minimalist, hyper-realistic macro photograph of a blooming pale pink peony and a translucent white magnolia branch resting in a slender clear glass vase. Soft morning sunlight filters through the delicate petals, casting crisp, ethereal shadows and water droplet reflections onto the paper surface.

   Use precise, editorial-grade English typography.
   At the top center, set the main title "BOTANICAL EPHEMERA" in an elegant, high-contrast deep forest-green serif font with generous letter spacing. Directly beneath it, set "A STUDY OF FORM, FRAGILITY & LIGHT" in small, crisp sans-serif uppercase.
   Along the left margin, set "Paeonia lactiflora / Magnolia denudata" in delicate vertical italics.
   At the bottom, use a three-column Swiss grid with sharp, legible small text:
   Left column: "DATES" followed by "MAY 14 — JUNE 30, 2026".
   Center column: "LOCATION" followed by "THE CONSERVATORY GALLERY, AMSTERDAM".
   Right column: "ADMISSION" followed by "OPEN DAILY 10:00 – 18:00".

   Leave balanced negative space. Give the paper an authentic letterpress print texture and render all lettering sharply with accurate spelling.
   ```

2. 等待生成完成，然后打开海报查看结果。

   ![使用 Qwen Image 2.1 生成的 Botanical Ephemera 展览海报](/images/manual/use-cases/lares-botanical-ephemera-poster.jpg#bordered){width=55%}

## 生成视频

本示例使用 MiniMax H3 将展览海报制作成动画。

1. 在同一对话中通过海报标题引用该海报，以便 Lares 将生成的图片用作首帧。描述需要运动的元素和保持固定的元素。

   ```text
   Use MiniMax H3 to generate a 5-second video at 480p. Use the "BOTANICAL EPHEMERA" poster from this conversation as the first frame and keep its vertical composition.

   Use a static, locked-off camera to create a living digital exhibition poster. Keep the textured off-white cotton paper and all English typography perfectly still, sharp, and undistorted throughout the shot.

   Within the central floral composition, let soft morning sunlight shift slowly across the flowers. The delicate pale pink peony petals and translucent white magnolia blossoms sway gently in a whisper-soft breeze. Their shadows lengthen and ripple softly across the paper. Tiny water droplets on the clear glass vase and petals catch the shifting sunbeams, producing luminous refractions and gentle glints. Keep the movement smooth and restrained.
   ```

2. 等待生成完成，然后播放视频查看结果。

   <video style="display: block; width: 100%; max-width: 360px; height: auto; margin-inline: auto;" controls playsinline preload="metadata" aria-label="Botanical Ephemera 动态展览海报" :poster="withBase('/images/manual/use-cases/lares-botanical-ephemera-poster.jpg')">
     <source :src="withBase('/images/manual/use-cases/lares-botanical-ephemera-motion-poster.mp4')" type="video/mp4">
     <a :href="withBase('/images/manual/use-cases/lares-botanical-ephemera-motion-poster.mp4')">打开动态海报</a>。
   </video>

## 常见问题

### 为什么 Lares 的模型选择器中缺少我的对话模型？

1. 打开对话模型应用，确认模型下载完成。
2. 在 Router 中打开 **Default models**，将该模型选为默认对话模型，并确认显示 **Callable**。
3. 在 Lares 中打开 **Settings** > **Models**，点击 **Refresh**，然后重新选择该模型。

### 为什么 Lares 找不到已安装的 Studio 模型？

1. 打开 Studio 应用，确认模型下载完成且生成服务正在运行。
2. 在 Router 中确认该模型显示 **Callable**。

## 了解更多

- [开始使用 Lares](lares.md)：准备对话模型并选择对话权限。
- [使用 Qwen Image 2.1 生成和编辑图片](qwen-image-2.1.md)：在 Studio 中使用参考照片、蒙版和背景工具编辑图片。
- [使用 H3 Image 生成和编辑产品图](h3-image.md)：使用 MiniMax H3 Image 创建和编辑产品图片。
- [使用 MiniMax H3 生成有声视频](minimax-h3.md)：探索 Studio 中的文本、首尾帧和参考视频模式。
- [使用 FastH3 生成视频](fasth3.md)：使用八步蒸馏模型快速生成视频。
