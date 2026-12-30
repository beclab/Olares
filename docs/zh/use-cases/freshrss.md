---
outline: [2, 3]
description: FreshRSS 可以将多个订阅源的文章汇集到网页阅读器中。安装时需要分别设置网页登录密码和第三方阅读器使用的 API 密码。
head:
  - - meta
    - name: keywords
      content: "Olares, FreshRSS, RSS 阅读器, API 密码"
app_version: "1.0.20"
doc_version: "1.1"
doc_updated: "2026-12-30"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/freshrss.md)为准。
:::

# 在 FreshRSS 中订阅信息源

FreshRSS 可以将多个订阅源的文章汇集到网页阅读器中。安装时需要分别设置网页登录密码和第三方阅读器使用的 API 密码。

安装 FreshRSS 需要 Olares 1.12.7 或更高版本。

## 设置管理员账号

:::warning 升级前备份数据和扩展
升级前，请备份 `data` 和 `extensions` 目录，并为两个目录各预留一份副本的空间。升级后 FreshRSS 使用副本。若回退到旧版，旧版将无法读取升级后的改动。
:::

1. 在应用市场安装 **FreshRSS**，填写邮箱地址和管理员用户名。
2. 设置管理密码（`ADMIN_PASSWORD`）和不同的 API 密码（`ADMIN_API_PASSWORD`），每个密码至少 7 个字符。
3. 从启动台打开 FreshRSS，使用管理员用户名和管理密码登录。

## 添加订阅源

1. 添加订阅，粘贴订阅源地址。例如，输入 `https://github.com/FreshRSS/FreshRSS/releases.atom` 可以订阅 FreshRSS 版本更新。
2. 保存并打开该订阅，确认能看到文章。

连接第三方阅读器时请使用 API 密码。阅读器还需能直接访问 [Olares 应用入口](../manual/olares/settings/manage-entrance.md)。如果访问时出现网页登录提示，阅读器可能无法完成认证。

## 了解更多

- [管理 FreshRSS 订阅源](https://freshrss.github.io/FreshRSS/en/users/02_First_steps.html#add-feeds)
- [选择兼容的阅读器和 API](https://freshrss.github.io/FreshRSS/en/users/06_Mobile_access.html)
