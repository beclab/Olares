---
outline: [2, 3]
description: 在 Olares 上检查 LocalAI 的 Hugging Face 下载设置，从模型库安装对话模型并测试本地推理。
head:
  - - meta
    - name: keywords
      content: "Olares, LocalAI, 模型库, Hugging Face 缓存"
app_version: "1.0.19"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/localai.md)为准。
:::

# 在 LocalAI 中运行对话模型

LocalAI 在 Olares 设备上运行模型。可以先选一个小型文本模型，确认下载和推理都能正常完成。

## 检查下载来源

1. 在 Olares 1.12.6 或更高版本的应用市场安装 **LocalAI**。安装包适用于配备 NVIDIA 显卡的 AMD64 设备，至少需要 2 GiB 可用显存和 20 GiB 磁盘空间。
2. 下载 Hugging Face 上的模型时，LocalAI 使用 Olares 中配置的 Hugging Face 服务地址和关联账号的令牌。如果模型需要授权，请先[申请访问权限并关联账号](../manual/hugging-face-access.md)。

应用内的 `/models` 存放已安装的模型。LocalAI 还会与其他兼容的 Olares 应用共用 `/cache/hf/hub` 下的 Hugging Face 缓存。即使文件已有缓存，也可能仍需在 LocalAI 中安装模型。

## 测试模型

1. 从启动台打开 LocalAI，浏览[模型库](https://localai.io/docs/models/)，根据设备可用内存和剩余磁盘空间选择对话模型。
2. 开始安装，等待模型出现在已安装列表中。
3. 打开 **Chat**，选择刚安装的模型，发送一个简短问题。首次回复需要加载模型，可能稍慢。

如果下载失败，请检查模型授权和下载来源。如果安装完成后无法加载，可以换一个更小的模型。

## 了解更多

- [使用 LocalAI API 发送文本生成请求](https://localai.io/docs/start/try-it-out/)
