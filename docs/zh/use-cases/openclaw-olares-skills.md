---
outline: [2, 3]
title: 使用 OpenClaw 管理 Olares
description: 授权 OpenClaw 管理 Olares 设备，在对话中查看应用的内存占用情况，并在不再需要时撤销授权。
head:
  - - meta
    - name: keywords
      content: Olares, OpenClaw, Olares CLI, Olares 技能, 设备管理, 内存占用, 账号授权
app_version: "3.0.5"
doc_version: "1.0"
doc_updated: "2026-12-31"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/openclaw-olares-skills.md)为准。
:::

# 使用 OpenClaw 管理 Olares

你可以直接在对话中让 OpenClaw 管理 Olares 设备。OpenClaw 会调用内置的 Olares 技能和 Olares CLI 来完成任务，例如管理文件、查看应用运行状态或监控资源使用情况。

## 学习目标

- 授权 OpenClaw 管理 Olares 设备。
- 撤销 OpenClaw 对 Olares 账号的访问权限。

## 前提条件

- Olares 1.12.8 或更高版本。
- 已安装 [OpenClaw](openclaw.md#安装-openclaw)，并能使用支持工具调用的模型[在浏览器中对话](openclaw.md#与-openclaw-对话)。
- 已准备好 Olares ID 和密码。

## 授权 OpenClaw 管理 Olares

日常对话无需登录 Olares CLI。要让助手管理设备，请在 OpenClaw 的终端中登录 Olares CLI。OpenClaw 重启后仍会保持登录状态。

1. 从启动台打开 **OpenClaw CLI (SSH)**。
2. 运行以下命令登录。将 `laresprime@olares.com` 替换为你的 Olares ID。

   ```bash
   olares-cli profile login --olares-id laresprime@olares.com
   ```

   :::warning
   OpenClaw 和沙盒中的脚本都能使用该账号的权限。请使用仅具备完成任务所需权限的账号登录。
   :::

3. 在终端中输入密码。如果提示输入验证码，也在终端中输入。
4. 运行以下命令，核对 Olares ID 和角色，确认登录的是你希望 OpenClaw 使用的账号。

   ```bash
   olares-cli profile whoami
   ```

5. 从启动台打开 **OpenClaw**，点击 **New session**，告诉助手你想做什么。例如，查看哪些应用占用的内存最多。

   ```text
   我的 Olares 设备上有哪些应用正在运行？每个应用占用多少内存？
   请按内存占用从高到低排列。
   ```

## 撤销 OpenClaw 对 Olares 账号的访问权限

在 **OpenClaw CLI (SSH)** 中运行以下命令，从沙盒中移除该账号的登录配置和保存的令牌。将 `laresprime@olares.com` 替换为登录时使用的 Olares ID。

```bash
olares-cli profile remove laresprime@olares.com
```

## 了解更多

- [Olares CLI 概述](../developer/cli-overview.md)：了解 AI 助手如何通过 Olares CLI 管理设备。
