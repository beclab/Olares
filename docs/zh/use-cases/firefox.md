---
outline: [2, 3]
description: Firefox 运行在 Olares 上，可以直接将文件保存到 Home 目录。远程文件选择器中的 /home 对应文件管理器中的 Home。
head:
  - - meta
    - name: keywords
      content: "Olares, Firefox, 浏览器, 下载目录, Home"
app_version: "1.0.20"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/firefox.md)为准。
:::

# 将 Firefox 下载的文件保存到 Olares

Firefox 运行在 Olares 上，可以直接将文件保存到 Home 目录。远程文件选择器中的 `/home` 对应文件管理器中的 Home。

## 打开远程 Firefox

1. 在 Olares 1.12.6 或更高版本的应用市场安装 Firefox。如果要指定起始页，请将 `FIREFOX_HOMEPAGE` 设为该页面的完整 HTTPS 地址。
2. 从启动台打开 Firefox。在远程 Firefox 窗口中进入常规设置，找到下载选项。

## 选择保存位置

1. 选择 `/home/Downloads` 作为下载目录，也可以设置为每次询问保存位置，下载时手动选择该目录。
2. 下载一个文件，在 Olares 文件管理器中打开 **Home** > **Downloads**。如果没有找到文件，请在远程 Firefox 的下载列表中查看实际保存位置。

## 了解更多

- [管理 Firefox 下载文件](https://support.mozilla.org/zh-CN/kb/where-find-and-manage-downloaded-files-firefox)
