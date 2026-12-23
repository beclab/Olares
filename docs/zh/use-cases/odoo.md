---
outline: [2, 3]
description: Olares 会准备 PostgreSQL 数据库并初始化 Odoo 基础模块。登录后即可选择团队需要的业务应用。
head:
  - - meta
    - name: keywords
      content: "Olares, Odoo, 业务应用, 管理员, SMTP"
app_version: "1.0.22"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/odoo.md)为准。
:::

# 在 Odoo 中启用第一个业务应用

Olares 会准备 PostgreSQL 数据库并初始化 Odoo 基础模块。登录后即可选择团队需要的业务应用。

## 修改初始账号

1. 在 Olares 1.12.6 或更高版本的应用市场安装 Odoo。从启动台打开 Odoo，使用 [Odoo 应用详情页](https://www.olares.com/market/app/market.olares/odoo)列出的初始管理员凭据登录。
2. 在账号安全设置中修改管理员密码。在用户设置中更新管理员的登录名和邮箱，再用新凭据登录。

## 启用业务应用

1. 打开**应用**，搜索 CRM 等模块。查看依赖项后启用该模块。
2. 在应用菜单中打开 CRM，查看销售管道。

如需发信，请[配置 Olares SMTP](../manual/configure-smtp.md)。端口 `587` 会自动使用 STARTTLS。如果服务商要求端口 `465` 使用隐式 TLS，请在 [Odoo 发件服务器](https://www.odoo.com/documentation/18.0/applications/general/email_communication/email_servers_outbound.html)中配置 SSL/TLS。

## 了解更多

- [启用和管理 Odoo 应用](https://www.odoo.com/documentation/18.0/zh_CN/applications/general/apps_modules.html)
