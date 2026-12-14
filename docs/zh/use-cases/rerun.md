---
outline: [2, 3]
description: 在 Olares 上安装 Rerun，通过邮箱验证码登录，并打开带浏览器引擎的首个工作区。
head:
  - - meta
    - name: keywords
      content: "Olares, Rerun, Supabase, 邮箱登录, 浏览器引擎"
app_version: "0.1.23"
doc_version: "1.11"
doc_updated: "2026-12-14"
---

# 在 Olares 上打开你的第一个 Rerun 工作区

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/rerun.md)为准。
:::

Rerun 为 AI 同事提供浏览器和可持久保存的文件。你可以复用本机其他 Olares 应用已经在用的 Supabase 实例，安装后通过邮箱登录自己的工作区。

## 学习目标

- 安装 Rerun 及其使用的本机数据库和邮件登录服务。
- 通过邮箱验证码登录，进入已连接浏览器引擎的工作区。

## 准备登录邮件

准备一台 **amd64** 架构的 Olares 设备，并为当前 Olares 用户配置 SMTP。Rerun 按这个发件服务及其加密设置发送验证码，Supabase 保留自己的邮件模板。

使用同一用户已安装的市场版 **Supabase**（0.0.15 或更高版本）。Rerun 通过 Supabase 在 Olares 设备上开放的会话连接池端口连接数据库。安装程序会在这个实例中创建专用数据库。Rerun 拥有独立的账号和文件卷，同一邮箱可以分别登录不同的应用。

## 获取 Supabase 服务角色密钥

管理员只需复制现有的 `SERVICE_ROLE_KEY`（`service_role`）。读取密钥不会轮换其他应用的密钥。此密钥可绕过行级安全策略，请仅在本机终端查看并粘贴到安装表单。

以下三种方式任选一种。将查到的值粘贴到 Rerun 安装表单的 `SUPABASE_SECRET_KEY` 字段。请勿将密钥发到聊天中或截屏分享。

### 向 Lares 询问命令

如果本机已安装 Olares CLI，可以将下面这段话复制给 Lares。

> 请找到本机市场版 Supabase 中包含 studio 容器且正在运行的 Pod。请用实际的命名空间和 Pod 名称，给我一条只读的 Olares CLI 命令，用于从 /runtime/keys.env 中只输出 SERVICE_ROLE_KEY。请勿执行这条命令，也不要读取密钥或在对话中显示密钥值。

检查 Lares 返回的命令，在本机管理员终端执行。如果没有安装 CLI，可使用下面的 Control Hub 方式。

### 通过 Control Hub 获取密钥

1. 打开 **Control Hub（控制面板）**，点击**浏览**，选择 Supabase 的命名空间。例如，用户 `one` 对应的命名空间为 `supabase-one`。
2. 在**部署**下选择 `supabase`，打开**容器组**，选择名称以 `supabase-` 开头且正在运行的 Pod。
3. 打开 `studio` 容器的终端，执行以下命令。

   ```sh
   . /runtime/keys.env && printenv SERVICE_ROLE_KEY
   ```

### 通过 Olares CLI 获取密钥

将 `USER` 替换为安装 Supabase 的 Olares 用户名。运行第一条命令，找到名称以 `supabase-` 开头且包含 `studio` 容器的运行中 Pod。用完整的 Pod 名称替换第二条命令中的 `POD`。

```sh
olares-cli cluster pod list -n supabase-USER
olares-cli cluster pod exec supabase-USER/POD -c studio -- sh -ec '. /runtime/keys.env && printenv SERVICE_ROLE_KEY'
```

## 安装并登录

1. 管理员在**应用市场**选择 **Rerun**，点击**安装**。将服务角色密钥粘贴到 `SUPABASE_SECRET_KEY`。安装程序会自动发现本机 Supabase 并初始化专用数据库。等待应用开始运行。
2. 从 Olares 桌面打开 **Rerun**。输入邮箱地址，点击 **Continue with email**。
3. 打开登录邮件，在刚才的页面输入六位验证码。如果没有收到邮件，检查垃圾邮件文件夹，并确认 Olares 用户的发件配置正常。

## 进入工作区并测试聊天

验证码通过后，Rerun 会自动打开 **My workspace**。首个工作区包含一个浏览器引擎。

保留**默认 · Rerun**，发送“46 加 37 等于几？只回答数字。”预期回复为 **83**。Rerun 使用 Olares Router 中的 `default-chat`，无需填写 OpenRouter API key。如果没有收到回复，请检查 Router 中是否有可用的默认聊天模型。

## 检查重启后的工作区

如果想验证数据是否保留，请先等待当前任务完成，再在应用市场中重启 Rerun。应用恢复运行后，从桌面重新打开 Rerun。在登录会话仍有效的情况下，你可以直接回到原工作区，查看之前的聊天记录和文件。

## 存储和备份

安装密钥保存在 Kubernetes Secret `rerun-installer` 中。每次重建 Web Pod 时，只有数据库初始化容器读取共享的服务角色密钥。运行中的服务使用 Rerun 专用凭据。

Supabase 托管 Rerun 的专用数据库。工作区文件和浏览器引擎数据各用一个 8 GiB 持久卷。请一并备份专用数据库、两个持久卷和 Rerun 安装密钥，并限制备份的访问权限。
