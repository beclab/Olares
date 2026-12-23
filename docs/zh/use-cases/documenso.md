---
outline: [2, 3]
description: Documenso 可以把 PDF 中的签名字段分配给指定收件人。邀请他人前，可以先用自己的邮箱体验签署流程。
head:
  - - meta
    - name: keywords
      content: "Olares, Documenso, PDF, 电子签署, SMTP"
app_version: "1.0.16"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/documenso.md)为准。
:::

# 用 Documenso 准备待签文档

Documenso 可以把 PDF 中的签名字段分配给指定收件人。邀请他人前，可以先用自己的邮箱体验签署流程。

## 设置邮件发送

1. 为验证邮件和签署邀请[配置 Olares SMTP](../manual/configure-smtp.md)。
2. 在 Olares 1.12.6 或更高版本的应用市场安装 Documenso。使用账号和密码验证的 SMTP 服务时，保留默认的 `smtp-auth` 传输方式。
3. 从启动台打开 Documenso，创建账号，按提示完成邮箱验证。

## 检查签署链接

1. 上传一份示例 PDF，将自己添加为签署人，放置签名字段并分配给自己的邮箱。
2. 将邀请发送给自己，在准备签署的设备上打开链接，确认能看到文档和签名位置。其他收件人也需要能访问 [Olares 入口](../manual/olares/settings/manage-entrance.md)。

## 了解更多

- [使用 Documenso 发送文档](https://docs.documenso.com/docs/users/getting-started/send-first-document)
