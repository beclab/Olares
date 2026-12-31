---
outline: [2, 3]
description: Cloudreve 通过自己的网页管理文件。默认上传目录位于 Olares 的应用数据空间，与文件管理器的 Home 目录分开。
head:
  - - meta
    - name: keywords
      content: "Olares, Cloudreve, 管理员, 上传, 本地存储"
app_version: "1.0.21"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/cloudreve.md)为准。
:::

# 设置 Cloudreve 文件存储

Cloudreve 通过自己的网页管理文件。默认上传目录位于 Olares 的应用数据空间，与文件管理器的 Home 目录分开。

## 首次登录管理员账号

1. 在 Olares 1.12.6 或更高版本的应用市场安装 **Cloudreve**，从启动台打开应用。
2. 保存首次启动时生成的管理员账号和密码。使用这组凭据登录并修改初始密码。

初始密码只在首次启动时显示。如果错过，请在控制面板中查看 Cloudreve 容器保留的[启动日志](../manual/olares/controlhub/manage-container.md#导出问题容器日志)。日志可能包含密码，请妥善保管。

## 验证文件上传

1. 在 Cloudreve 中新建文件夹，从电脑上传一份小文档。
2. 刷新页面，打开该文件夹并下载文件。如果想更改后续上传的存储位置，可以在 Cloudreve 中配置存储策略。

## 了解更多

- [配置 Cloudreve 本地存储策略](https://docs.cloudreve.org/en/usage/storage/local)
