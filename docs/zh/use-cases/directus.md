---
outline: [2, 3]
description: Directus 使用集合管理记录。你可以在网页中定义数据结构并录入数据。
head:
  - - meta
    - name: keywords
      content: "Olares, Directus, 数据模型, 集合, 权限"
app_version: "1.0.28"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/directus.md)为准。
:::

# 在 Directus 中创建集合

Directus 使用集合管理记录。你可以在网页中定义数据结构并录入数据。

## 设置管理员凭据

1. 在 Olares 1.12.7 或更高版本的应用市场安装 Directus。使用密码管理器生成长随机字符串，替换 `SECRET` 占位值。妥善保存，重启时保持不变。
2. 填写管理员邮箱并单独设置至少 6 个字符的登录密码。从启动台打开 Directus，使用该邮箱和密码登录。

## 创建集合

1. 在数据模型设置中新建 `books` 集合，保留自动生成的主键，添加名为 `title` 的字符串字段。
2. 在内容管理区打开该集合，添加一条记录并保存。从列表中打开记录，查看书名。

## 了解更多

- [管理 Directus 集合](https://directus.com/docs/guides/data-model/collections)
