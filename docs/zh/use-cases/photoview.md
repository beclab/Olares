---
outline: [2, 3]
description: Photoview 可以直接为已有照片建立索引，无需重新上传。文件管理器中的 Home 在 Photoview 中对应 /data。
head:
  - - meta
    - name: keywords
      content: "Olares, Photoview, 照片路径, 相册, 扫描"
app_version: "1.0.18"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/photoview.md)为准。
:::

# 用 Photoview 扫描照片目录

Photoview 可以直接为已有照片建立索引，无需重新上传。文件管理器中的 Home 在 Photoview 中对应 `/data`。

## 设置照片路径

1. 在 Olares 1.12.7 或更高版本的应用市场安装 **Photoview**。在文件管理器中找到要扫描的目录，例如 `Home/Pictures/Trips`。
2. 从启动台打开 Photoview，在初始化向导中设置管理员用户名和密码。
3. 将路径开头的 `Home` 换成 `/data`，在照片路径中填入 `/data/Pictures/Trips`。上游 Docker 示例中的 `/photos` 在 Olares 上指向另一个目录。

## 检查首次扫描结果

1. 完成初始化后，打开 **Settings**，点击 **Scan All** 开始扫描。
2. 打开相册，确认能找到熟悉的照片。如果相册为空，请对照文件管理器检查目录层级和名称大小写。

## 了解更多

- [使用 Photoview 初始化向导](https://photoview.github.io/en/docs/getting-started/#setup-wizard)
