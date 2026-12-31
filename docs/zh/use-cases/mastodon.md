---
outline: [2, 3]
description: 在 Olares 上为 Mastodon 准备 MinIO 存储和 SMTP 发信服务，登录站点所有者账号并核对实例域名。
head:
  - - meta
    - name: keywords
      content: "Olares, Mastodon, MinIO, SMTP, 实例域名"
app_version: "1.0.33"
doc_version: "1.2"
doc_updated: "2026-12-30"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/mastodon.md)为准。
:::

# 在 Olares 上初始化 Mastodon 实例

Mastodon 账号地址包含实例域名。Olares 使用 Mastodon 网页入口的域名作为实例域名。[初始化后更换域名](https://docs.joinmastodon.org/admin/config/#local_domain)可能导致已有账号和跨站通信出现问题。

安装 Mastodon 需要 Olares 1.12.7 或更高版本。

## 准备存储和邮件服务

:::warning 升级前停止 Mastodon
停止应用后，请确认剩余空间足以复制本地媒体和 Redis 数据。升级完成后，Mastodon 会保留原目录，并将新数据写入新目录。
:::

1. 确认已安装 **MinIO** 用于存储媒体文件。如有需要，请联系 Olares 管理员从应用市场安装。
2. 为当前 Olares 账号[配置 SMTP 发信](/zh/manual/configure-smtp)。Mastodon 使用这些设置发送确认和密码重置邮件。

## 登录站点所有者账号

1. 在应用市场安装 **Mastodon**。将 `USER_EMAIL` 设为自己可以收信的邮箱，为 `USER_PASSWORD` 设置强密码。
2. 从启动台打开 Mastodon，用刚设置的邮箱和密码登录。应用会在初始化时创建用户名为 `mastodon` 的账号，并赋予 **Owner** 角色。
3. 打开个人资料，核对 `@mastodon@<instance-domain>` 中的域名是否与**设置** > **应用** > **Mastodon** 中的网页入口域名一致。确认可以打开 **Preferences** > **Administration**。

邀请其他人之前，请先检查 [Olares 入口的访问权限](../manual/olares/settings/manage-entrance.md)。在本地成功登录只说明你可以访问自己的实例。

## 了解更多

- [填写 Mastodon 实例的站点信息](https://docs.joinmastodon.org/admin/setup/#info)
