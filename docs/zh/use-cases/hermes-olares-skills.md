---
outline: [2, 3]
description: 在 Hermes Agent 的网页终端中登录 Olares CLI，通过对话查看设备资源，并在不再需要时撤销授权。
head:
  - - meta
    - name: keywords
      content: Olares, Hermes Agent, Olares CLI, Olares 技能, 设备管理, 授权
app_version: "1.0.4"
doc_version: "1.0"
doc_updated: "2026-12-25"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/hermes-olares-skills.md)为准。
:::

# 使用 Hermes Agent 管理 Olares

你可以直接在对话中管理 Olares 设备。Hermes 会使用内置的 Olares 技能和 Olares CLI 执行你的请求，例如整理文件、查看应用状态或监控资源使用情况。

## 学习目标

- 授权 Hermes Agent 管理你的 Olares 设备。
- 在不再需要时撤销授权。

## 前提条件

- 已在 Olares 上[安装 Hermes Agent](hermes.md#安装-hermes-agent)。
- 你的 Olares ID 和密码。

## 授权 Hermes Agent 管理 Olares

1. 在对话中展开右侧边栏，点击 **+**，选择 **Terminal**。
2. 运行以下命令登录。将 `laresprime@olares.com` 替换为你的 Olares ID。

   ```bash
   olares-cli profile login --olares-id laresprime@olares.com
   ```

   :::warning
   Hermes 和沙盒中的脚本都可以使用该账号的权限。请确保该账号只拥有完成任务所需的权限。
   :::

3. 在终端中输入密码。如需验证，请按提示输入验证码。
4. 运行以下命令，确认显示的 Olares ID 和角色与要授权的账号一致。

   ```bash
   olares-cli profile whoami
   ```

5. 回到对话，告诉 Hermes 你需要它做什么。例如，启动另一个本地模型前，你可以先询问 GPU 显存的使用情况。

   ```text
   我的 Olares 设备现在用了多少 GPU 显存？还剩多少可用显存？
   ```

## 撤销 Hermes Agent 对 Olares 账号的访问权限

在 Hermes 终端中运行以下命令，从沙盒中移除账号配置及保存的令牌。将 `laresprime@olares.com` 替换为你登录时使用的 Olares ID。

```bash
olares-cli profile remove laresprime@olares.com
```

## 了解更多

- [Olares CLI 概览](../developer/cli-overview.md)：了解 AI 助手如何管理你的 Olares 设备。
