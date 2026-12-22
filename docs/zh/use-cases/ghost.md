---
outline: [2, 3]
description: Ghost 的公开站点和编辑后台共用一个域名。Olares 对管理路径单独验证身份。在站点域名后加上 /ghost 即可进入后台。
head:
  - - meta
    - name: keywords
      content: "Olares, Ghost, 内容发布, MySQL, SMTP"
app_version: "1.0.23"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/ghost.md)为准。
:::

# 用 Ghost 创建内容站点

Ghost 的公开站点和编辑后台共用一个域名。Olares 对管理路径单独验证身份。在站点域名后加上 `/ghost` 即可进入后台。

## 创建站点所有者账号

1. 在 Olares 1.12.7 或更高版本上确认 **MySQL** 8.0 或更高版本正在运行。如有需要，先从应用市场安装 MySQL，再安装 **Ghost**。
2. 从启动台打开 Ghost，访问站点的 `/ghost` 路径。按提示完成 Olares 身份验证，再填写站点标题、所有者姓名、邮箱和密码。
3. 在编辑器中新建草稿，发布前先预览页面。

## 开启后台新设备邮件验证

Olares 安装包默认关闭这项功能。如果需要在后台成员使用新设备登录时验证身份，请先配置发信服务。

1. [在 Olares 中配置 SMTP](../manual/configure-smtp.md)，确认可以收到测试邮件。
2. 在 Ghost 的[应用专属变量](../manual/olares/settings/manage-app-env.md#编辑应用专属变量)中，将 `STAFF_DEVICE_VERIFICATION` 设为 `true` 并保存。
3. 保留当前登录会话，使用另一个浏览器登录，检查是否收到验证邮件。

## 了解更多

- [使用 Ghost 编辑器撰写和预览文章](https://ghost.org/help/using-the-editor/)
