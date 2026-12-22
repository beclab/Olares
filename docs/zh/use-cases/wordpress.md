---
outline: [2, 3]
description: Olares 使用安装时设置的管理员账号初始化 WordPress。访客通过站点首页浏览公开内容，编辑人员通过 /wp-admin 登录后台。
head:
  - - meta
    - name: keywords
      content: "Olares, WordPress, MariaDB, wp-admin, 站点设置"
app_version: "1.1.28"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/wordpress.md)为准。
:::

# 搭建 WordPress 站点

Olares 使用安装时设置的管理员账号初始化 WordPress。访客通过站点首页浏览公开内容，编辑人员通过 `/wp-admin` 登录后台。

## 打开管理后台

1. 在 Olares 1.12.7 或更高版本上确认 **MariaDB** 10 或更高版本正在运行。如有需要，先从应用市场安装 MariaDB。
2. 从应用市场安装 **WordPress**，设置管理员用户名和密码，等待初始化完成。
3. 从启动台打开 WordPress，在同一域名下访问 `/wp-admin`，使用安装时设置的账号登录。

## 发布前检查站点

1. 在常规设置中检查站点标题和管理邮箱，将占位邮箱换成你能收信的地址。
2. 新建文章，保存为草稿并预览。确认内容可以公开后再发布。

## 了解更多

- [使用 WordPress 区块编辑器编辑文章](https://wordpress.org/documentation/article/wordpress-block-editor/)
