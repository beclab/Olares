---
outline: [2, 3]
description: NocoBase 可以分别配置数据结构和操作界面。先定义数据表，再用表格区块展示记录。
head:
  - - meta
    - name: keywords
      content: "Olares, NocoBase, 数据表, 表格区块"
app_version: "1.0.19"
doc_version: "1.1"
doc_updated: "2026-12-30"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/nocobase.md)为准。
:::

# 在 NocoBase 中展示数据记录

NocoBase 可以分别配置数据结构和操作界面。先定义数据表，再用表格区块展示记录。

安装 NocoBase 需要 Olares 1.12.7 或更高版本。

## 修改管理员凭据

:::info 升级所需空间
如果升级需要复制文件，请先检查符号链接。除完整副本所需的空间外，还要预留副本大小的 10% 和额外的 64 MiB。
:::

1. 在应用市场安装 NocoBase。从启动台打开应用，使用 [NocoBase 应用详情页](https://www.olares.com/market/app/market.olares/nocobase)中的初始账号和密码登录。
2. 邀请其他用户前，请先修改默认管理员邮箱和密码。

## 在页面上展示数据

1. 打开主数据源，创建项目数据表，添加用于保存项目名称的文本字段。
2. 进入界面配置模式，添加页面和表格区块。选择项目数据表，显示项目名称字段。
3. 启用新增记录操作，在表单中添加名称字段，录入并保存一个项目。确认表格中显示了这条记录。

## 了解更多

- [管理 NocoBase 数据源](https://nocode.docs.nocobase.com/data-sources)
