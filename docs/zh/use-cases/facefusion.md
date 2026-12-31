---
outline: [2, 3]
description: FaceFusion 使用 Olares 设备的 GPU 处理人像。可以用自己的两张照片，了解源图和目标图分别如何影响结果。
head:
  - - meta
    - name: keywords
      content: "Olares, FaceFusion, 人像处理, 源图, 目标图"
app_version: "1.1.15"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/facefusion.md)为准。
:::

# 用 FaceFusion 处理人像

FaceFusion 使用 Olares 设备的 GPU 处理人像。可以用自己的两张照片，了解源图和目标图分别如何影响结果。

## 启动共享服务

1. 请管理员在 Olares 1.12.6 或更高版本的应用市场安装 FaceFusion。设备需配备兼容的 NVIDIA GPU，并有至少 3 GiB 可用显存。
2. 从启动台打开[共享应用](../manual/olares/market/shared-apps.md)，等待模型下载完成并进入编辑界面。如果下载失败，请检查 [Hugging Face 访问设置](../manual/hugging-face-access.md)。

## 准备并保存图片

1. 选择换脸处理器。将一张清晰的正脸照设为源图，另一张照片设为目标图。目标图决定构图和背景。
2. 查看预览，开始处理。完成后从浏览器下载输出图片。

## 了解更多

- [了解 FaceFusion 换脸处理器设置](https://docs.facefusion.io/usage/cli-arguments/processors/face-swapper)
