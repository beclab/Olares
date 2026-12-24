---
outline: [2, 3]
description: Teable 用空间管理项目，每个项目可以包含多张数据表。邀请协作者时，可以根据对方需要访问的表来选择授权范围。
head:
  - - meta
    - name: keywords
      content: "Olares, Teable, 数据表, 空间邀请, SMTP"
app_version: "1.0.28"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/teable.md)为准。
:::

# 在 Teable 中创建并共享工作空间

Teable 用空间管理项目，每个项目可以包含多张数据表。邀请协作者时，可以根据对方需要访问的表来选择授权范围。

## 创建数据表

1. 在 Olares 1.12.7 或更高版本的应用市场安装 Teable。如需通过邮件邀请成员，请先[配置 Olares 发信服务](../manual/configure-smtp.md)。
2. 从启动台打开 Teable，按提示完成 Olares 验证，注册或登录 Teable 账号。
3. 创建空间和项目。在项目中新建表格，添加任务名称和截止日期字段，录入一条任务。

## 邀请协作者

1. 要共享整个空间，请打开空间的协作者设置。只需共享一个项目时，请从该项目发起邀请。
2. 选择角色，发送邀请邮件或复制邀请链接。受邀人还需要能访问 [Olares 应用入口](../manual/olares/settings/manage-entrance.md)。
3. 请受邀人打开表格，确认能按分配的角色操作。如果收不到邮件，请检查 Olares 中的发件地址和 SMTP 设置。

## 了解更多

- [管理 Teable 空间邀请](https://help.teable.ai/zh/basic/space/space-invite)
