---
outline: [2, 3]
description: Chromium 运行在 Olares 设备上。本机浏览器显示远程浏览器窗口，下载和浏览数据保存在远程环境中。
head:
  - - meta
    - name: keywords
      content: "Olares, Chromium, 浏览器, 起始页, 下载"
app_version: "1.0.18"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/chromium.md)为准。
:::

# 在 Olares 上使用 Chromium 浏览网页

Chromium 运行在 Olares 设备上。本机浏览器显示远程浏览器窗口，下载和浏览数据保存在远程环境中。

## 设置起始页

1. 在 Olares 1.12.6 或更高版本的应用市场安装 Chromium。如需指定启动时打开的页面，请将 `CHROME_HOMEPAGE` 设为完整网址，例如 `https://example.com/`。
2. 从启动台打开 Chromium。在远程窗口内的地址栏中输入其他网址。

## 查找下载文件

1. 在远程浏览器中下载一个小文件。打开远程浏览器的下载列表，选择在文件夹中显示该文件。
2. 在远程窗口中确认保存位置。此安装包将浏览器配置保存在应用数据中，未挂载 Olares 文件管理器的 Home 目录。清理应用数据前，请先备份需要保留的文件。

## 了解更多

- [管理 Chromium 系浏览器的下载文件](https://support.google.com/chrome/answer/95759)
- [了解容器版浏览器的操作方式](https://docs.linuxserver.io/images/docker-chromium/)
