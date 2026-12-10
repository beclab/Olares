---
outline: [2, 3]
description: 在 Olares 上安装 Browser Workspace，通过邮箱验证码登录，并打开带浏览器引擎的首个工作区。
head:
  - - meta
    - name: keywords
      content: "Olares, Browser Workspace, Rerun, Supabase, 邮箱登录, 浏览器引擎"
app_version: "0.1.16"
doc_version: "1.5"
doc_updated: "2026-12-10"
---

# 在 Olares 上打开你的第一个 Browser Workspace 工作区

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/browser-workspace.md)为准。
:::

Browser Workspace 基于 Rerun，为 AI 同事提供浏览器和可持久保存的文件。你可以复用本机其他 Olares 应用已经在用的 Supabase 实例，安装后通过邮箱登录自己的工作区。

## 学习目标

- 安装 Browser Workspace 及其使用的本机数据库和邮件登录服务。
- 通过邮箱验证码登录，进入已连接浏览器引擎的工作区。

## 准备登录邮件

准备一台 **amd64** 架构的 Olares 设备，并为当前 Olares 用户配置 SMTP。Browser Workspace 按这个发件服务及其加密设置发送验证码，Supabase 保留自己的邮件模板。

使用同一用户已安装的市场版 **Supabase**（0.0.15 或更高版本）。Browser Workspace 通过 Supabase 在 Olares 设备上开放的会话连接池端口连接数据库。安装程序会在这个实例中创建专用数据库。Browser Workspace 拥有独立的账号和文件桶，同一邮箱可以分别登录不同的应用。

## 安装并登录

1. 管理员在**应用市场**选择 **Browser Workspace**，点击**安装**。把同一项目的 **anon** key 填入 `SUPABASE_PUBLISHABLE_KEY`，把 **service_role** key 填入 `SUPABASE_SECRET_KEY`（仅服务端）。两个项目密钥都只在服务端使用，安装时填写一次即可。安装程序会读取本机 Supabase 地址并自动执行数据库迁移。等待应用开始运行。
2. 从 Olares 桌面打开 **Browser Workspace**。登录页显示上游应用名 Rerun。输入邮箱地址，点击 **Continue with email**。
3. 打开登录邮件，在刚才的页面输入六位验证码。如果没有收到邮件，检查垃圾邮件文件夹，并确认 Olares 用户的发件配置正常。

## 进入工作区

按欢迎页面的提示操作。第一个工作区自带一个浏览器引擎。引擎就绪后即可进入工作区，全新安装时默认名称为 **My workspace**。关闭标签页后，再从 Olares 桌面打开应用即可回到原工作区。

让 AI 同事执行任务前，先连接模型提供商。Supabase 保存应用的专用数据库和文件桶，浏览器引擎自己的文件保存在 Olares 应用数据中。升级时使用市场的升级操作，以保留工作区。备份时请同时保存专用数据库、Supabase Storage、引擎数据和 Rerun 安装密钥。
