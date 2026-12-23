---
outline: [2, 3]
description: 在 Olares 上配置 PhotoPrism，直接为主目录下 Pictures 文件夹中的照片建立索引，并在照片库中查找原图。
head:
  - - meta
    - name: keywords
      content: "Olares, PhotoPrism, 照片库, 索引"
app_version: "1.0.23"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/photoprism.md)为准。
:::

# 用 PhotoPrism 索引 Olares 中的照片

Olares 文件管理器中主目录下的 `Pictures` 文件夹，对应 PhotoPrism 的 `/photoprism/originals/Pictures`。你可以直接为其中的照片建立索引，无需再导入一份。

## 配置 PhotoPrism 并添加测试照片

1. 在 Olares 1.12.7 或更高版本的应用市场安装 **PhotoPrism**，设置管理员用户名 `PHOTOPRISM_ADMIN_USERNAME` 和密码 `PHOTOPRISM_ADMIN_PASSWORD`。
2. 打开文件管理器，在主目录下的 `Pictures` 中放一张文件名容易辨认的 JPEG 照片。
3. 从启动台打开 PhotoPrism，使用安装时设置的管理员账号和密码登录。

## 为 Pictures 文件夹建立索引

1. 打开 **Library** > **Index**，在原图库中选择 `Pictures`，将扫描范围限定在这个文件夹。
2. 点击 **Start**。[索引程序](https://docs.photoprism.app/user-guide/library/originals/)会直接读取原图，无需移动文件。
3. 索引完成后，在 **Search** 中找到这张照片，打开详情核对文件名。

后续通过文件管理器添加照片后，如果照片没有出现，可以再次运行索引。修改这里的原图也会影响 Olares 中的同一份文件。

## 了解更多

- [使用 PhotoPrism 搜索筛选条件查找照片](https://docs.photoprism.app/user-guide/search/filters/#filter-reference)
