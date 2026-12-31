---
outline: [2, 3]
description: JDownloader 2 默认将文件下载到 /output，对应 Olares 文件管理器中的 Home/Downloads/jdownloader2。
head:
  - - meta
    - name: keywords
      content: "Olares, JDownloader 2, 下载目录, 外部存储"
app_version: "1.0.14"
doc_version: "1.1"
doc_updated: "2026-12-30"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/jdownloader-2.md)为准。
:::

# 将 JDownloader 2 下载的文件保存到 Olares

JDownloader 2 默认将文件下载到 `/output`，对应 Olares 文件管理器中的 `Home/Downloads/jdownloader2`。

安装 JDownloader 2 需要 Olares 1.12.7 或更高版本。

## 确认下载位置

1. 在应用市场安装 **JDownloader 2**，从启动台打开应用。
2. 添加一个你有权下载的小文件直链。在链接抓取器中确认保存位置，开始下载。
3. 下载完成后，在 `Home/Downloads/jdownloader2` 中查找文件。如果应用按下载包名称创建了子文件夹，也请打开查看。

## 更改下载目录

1. 打开 JDownloader 2 的下载设置。在 `/downloads/home` 下选择 Home 中的目录，或在 `/downloads/external` 下选择外部存储目录。
2. 开始下一次下载前，检查新下载包的保存路径。已添加的下载包可能保留原来的路径。

## 了解更多

- [了解 JDownloader 2 容器中的数据目录](https://github.com/jlesage/docker-jdownloader-2#data-volumes)
- [了解 JDownloader 与 Sonarr、Radarr 的兼容性](arrs.md#为什么我无法将某些应用-如-jdownloader-连接到我的媒体管理器)
