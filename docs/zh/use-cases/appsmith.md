---
outline: [2, 3]
description: Appsmith 可以用组件搭建内部工具。接入数据库前，你可以先创建一个交互页面。
head:
  - - meta
    - name: keywords
      content: "Olares, Appsmith, 组件, 仪表盘"
app_version: "1.0.17"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/appsmith.md)为准。
:::

# 用 Appsmith 搭建应用页面

Appsmith 可以用组件搭建内部工具。接入数据库前，你可以先创建一个交互页面。

## 创建应用

1. 在 Olares 1.12.6 或更高版本的应用市场安装 Appsmith。从启动台打开应用，在当前实例上注册首个账号。
2. 进入工作空间，创建空白应用。将输入框和文本组件拖到画布上。

## 关联组件

1. 查看输入框的组件名。假设名称为 `Input1`，将文本组件的内容设为以下表达式。请按实际名称替换。

   ```text
   {{Input1.text}}
   ```
2. 预览页面，在输入框中填写项目名，观察文本组件是否同步更新。

## 了解更多

- [构建第一个 Appsmith 应用](https://docs.appsmith.com/getting-started/tutorials/build-your-first-app)
