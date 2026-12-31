---
outline: [2, 3]
description: Rembg 可以在 Olares 上分离主体和背景。初次使用时可以选择一张主体轮廓清晰的照片。
head:
  - - meta
    - name: keywords
      content: "Olares, Rembg, 抠图, 透明 PNG"
app_version: "1.1.17"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/rembg.md)为准。
:::

# 用 Rembg 去除图片背景

Rembg 可以在 Olares 上分离主体和背景。初次使用时可以选择一张主体轮廓清晰的照片。

## 等待模型就绪

1. 请管理员在 Olares 1.12.6 或更高版本的应用市场安装 Rembg。此版本需要配备 NVIDIA GPU 的 AMD64 设备。
2. 从启动台打开[共享应用](../manual/olares/market/shared-apps.md)。Olares 会在安装过程中下载模型包。如果看到进度页面，请等待图片处理界面出现。

## 保存抠图结果

1. 上传照片，使用默认模型移除背景，检查主体边缘。
2. 将结果下载为 PNG，在编辑器中放到有颜色的底图上，查看背景是否透明。

## 了解更多

- [查看 Rembg 支持的背景移除模型](https://github.com/danielgatis/rembg/tree/v2.0.68#models)
