---
outline: [2, 3]
description: 使用 Hoppscotch 可以直接在浏览器中测试 HTTP 请求。需要登录账号同步数据时，应用默认使用 Olares 的发信设置。
head:
  - - meta
    - name: keywords
      content: "Olares, Hoppscotch, REST, HTTP 请求, SMTP"
app_version: "1.0.21"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/hoppscotch.md)为准。
:::

# 用 Hoppscotch 发送 API 请求

使用 Hoppscotch 可以直接在浏览器中测试 HTTP 请求。需要登录账号同步数据时，应用默认使用 Olares 的发信设置。

## 测试 GET 请求

1. 在 Olares 1.12.6 或更高版本的应用市场安装 **Hoppscotch**，从启动台打开应用。
2. 选择 `GET`，将请求地址设为 `https://echo.hoppscotch.io/`，无需填写认证信息。
3. 发送请求，确认状态码为 `200`，响应正文中包含 `"method": "GET"`。

## 配置邮箱登录

1. [在 Olares 中配置 SMTP](../manual/configure-smtp.md)。保持 `MAILER_USE_CUSTOM_CONFIGS` 为 `true`，让应用读取 Olares 中各项 SMTP 设置。
2. 在 Hoppscotch 中选择邮箱登录，输入邮箱地址，打开邮件中的登录链接完成验证。

## 了解更多

- [在 Hoppscotch 中测试 REST API](https://docs.hoppscotch.io/documentation/features/rest-api-testing)
- [导入 Duix.Avatar 的 API 集合](duix-avatar.md#将-api-集合导入-hoppscotch)
