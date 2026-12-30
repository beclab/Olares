---
outline: [2, 3]
description: DeepSeek-OCR2 WebUI V3 使用 Olares 设备的 GPU 识别文字。处理整份 PDF 前，可以先用一张图片检查识别效果。
head:
  - - meta
    - name: keywords
      content: "Olares, DeepSeek-OCR2 WebUI V3, DeepSeek-OCR-2, 文字识别"
app_version: "1.1.26"
doc_version: "1.1"
doc_updated: "2026-12-30"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/deepseek-ocr.md)为准。
:::

# 用 DeepSeek-OCR2 WebUI V3 识别图片和 PDF

DeepSeek-OCR2 WebUI V3 使用 Olares 设备的 GPU 识别文字。处理整份 PDF 前，可以先用一张图片检查识别效果。

安装 DeepSeek-OCR2 WebUI V3 需要 Olares 1.12.7 或更高版本。

## 启动共享服务

1. 请管理员在应用市场中确认设备满足 GPU 和内存要求，然后安装 **DeepSeek-OCR2 WebUI V3**。
2. 从启动台打开这个[共享应用](../manual/olares/market/shared-apps.md)，等待下载页自动切换到识别界面。如果下载失败，请管理员检查 Olares 的 [Hugging Face 访问设置](../manual/hugging-face-access.md)。

## 核对识别结果

1. 上传一张包含几行文字的清晰截图，选择 **OCR** 模式并开始识别。
2. 将输出与截图对照，重点检查数字和标点。对于含标题或表格的页面，可以上传 PDF，尝试用 **Document** 模式保留版面结构。

## 了解更多

- [了解 DeepSeek-OCR WebUI 的识别模式](https://github.com/neosun100/DeepSeek-OCR-WebUI#-recognition-modes)
