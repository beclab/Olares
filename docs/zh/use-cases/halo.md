---
outline: [2, 3]
description: Halo 的博客和管理后台共用一个 Olares 域名。访客可以通过公开站点地址阅读已发布的文章。
head:
  - - meta
    - name: keywords
      content: "Olares, Halo, 博客, 管理后台, 邮件通知"
app_version: "1.1.32"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/halo.md)为准。
:::

# 用 Halo 搭建博客

Halo 的博客和管理后台共用一个 Olares 域名。访客可以通过公开站点地址阅读已发布的文章。

## 初始化站点

1. 在 Olares 1.12.7 或更高版本的应用市场安装 Halo。从启动台打开应用，按提示完成 `/system/setup` 的 Olares 身份验证。
2. 确认外部访问地址与访客使用的 HTTPS 地址一致，去掉初始化页面的路径。填写站点标题，使用自己的邮箱创建管理员账号。
3. 在同一域名下打开 `/console`，使用刚创建的账号登录。

## 预览文章

1. 新建文章，填写标题和正文，保存草稿。
2. 预览草稿并检查排版，确认内容可以公开后再发布。

如需接收评论通知，请在 Halo 的通知设置中启用邮件通知器，填写邮件服务商提供的 SMTP 参数。当前安装包不会自动读取 Olares 的 SMTP 设置。

## 了解更多

- [撰写第一篇 Halo 文章](https://docs.halo.run/guide/first-post)
- [配置站点通知](https://docs.halo.run/guide/use/settings)
