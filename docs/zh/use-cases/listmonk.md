---
outline: [2, 3]
description: Listmonk 可以管理订阅者、邮件列表和邮件活动。创建第一封简报前，需要在 Listmonk 内配置发信服务。
head:
  - - meta
    - name: keywords
      content: "Olares, Listmonk, 邮件订阅, SMTP, 邮件活动"
app_version: "1.0.21"
doc_version: "1.1"
doc_updated: "2026-12-30"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/listmonk.md)为准。
:::

# 在 Listmonk 中准备邮件简报

Listmonk 可以管理订阅者、邮件列表和邮件活动。创建第一封简报前，需要在 Listmonk 内配置发信服务。

## 设置发信服务

:::details 升级前的准备
升级前，请为受影响的文件预留一份副本的空间。如果升级后 Listmonk 无法启动，请保留应用，按[恢复指南](https://github.com/beclab/apps/blob/main/listmonk/RECOVERY.md)处理。
:::

1. 在 Olares 1.12.7 或更高版本的应用市场安装 Listmonk。从启动台打开应用，按首次启动提示创建管理员账号。
2. 打开 Listmonk 的 SMTP 设置。当前安装包不会自动读取 Olares 的 SMTP 变量。请填写邮件服务商提供的服务器地址、端口、加密方式、用户名和密码。
3. 设置服务商允许使用的发件地址，保存后向自己的邮箱发送测试邮件。

## 预览邮件活动

1. 新建私有列表，将自己的邮箱添加为订阅者。
2. 为该列表创建邮件活动草稿。预览邮件，并在安排发送前核对发件人、主题和目标列表。

## 了解更多

- [了解 listmonk 的列表和邮件活动](https://listmonk.app/docs/concepts/)
- [配置 SMTP 发信](https://listmonk.app/docs/configuration/#smtp)
