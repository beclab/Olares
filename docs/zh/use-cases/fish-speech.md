---
outline: [2, 3]
description: Fish Speech 使用 Fish Audio S2 Pro 将文字转换为语音。共享服务首次启动时，Olares 会自动下载模型。
head:
  - - meta
    - name: keywords
      content: "Olares, Fish Speech, 语音合成, 参考音频"
app_version: "1.1.22"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/fish-speech.md)为准。
:::

# 用 Fish Speech 合成语音

Fish Speech 使用 Fish Audio S2 Pro 将文字转换为语音。共享服务首次启动时，Olares 会自动下载模型。

## 等待语音模型就绪

1. 请管理员在运行 Olares 1.12.7 或更高版本且配有兼容 NVIDIA GPU 的设备上，从应用市场安装 **Fish Speech**。所有用户共用这一个[共享应用](../manual/olares/market/shared-apps.md)。
2. 从启动台打开 Fish Speech。模型下载完成且服务就绪后，下载页面会自动切换到语音合成界面。

如果下载失败，请管理员检查[系统级 Hugging Face 设置](../manual/hugging-face-access.md)，确认能下载 `fishaudio/s2-pro`。

## 合成一段语音

1. 输入要朗读的句子。如果想使用自己的声音，上传一段 10 到 30 秒的清晰本人录音，在参考文本中逐字填写录音内容。
2. 开始合成并播放结果，确认朗读的是新句子。如果听到的是参考录音中的内容，请检查两处文本是否填反。

## 了解更多

- [了解 Fish Speech 的 WebUI 推理功能](https://speech.fish.audio/zh/inference/#webui)
