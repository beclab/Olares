---
outline: [2, 3]
title: OpenClaw 常见问题
description: 在 Olares 上检查 OpenClaw 设置，排查对话、沙盒工具和设备连接问题，并重启 Gateway。
head:
  - - meta
    - name: keywords
      content: Olares, OpenClaw, 常见问题, Router, Gateway, 终端, 问题排查
app_version: "3.0.2"
doc_version: "1.0"
doc_updated: "2026-12-31"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/openclaw-common-issues.md)为准。
:::

# OpenClaw 常见问题

本文介绍在 Olares 上使用 OpenClaw 时可能遇到的常见问题及解决方法。

如果你使用的是 **OpenClaw (Legacy)**，请参阅 [OpenClaw (Legacy) 常见问题](openclaw-legacy/openclaw-common-issues.md)。

## 为什么 OpenClaw 不回复消息？

如果 OpenClaw 使用 Router 的默认聊天模型，先检查模型是否可用。

1. 从启动台打开 Router，进入 **Default models**，找到 `default-chat`。
2. 如果当前模型不可用，等待模型启动，或请管理员[选择一个正在运行的模型](olares-router.md#选择系统默认名)。更改 `default-chat` 会影响所有使用它的应用。
3. 当状态显示为 **Callable** 时，返回 OpenClaw，重新发送消息。

如果对话内容超出了模型的上下文窗口，可以新建对话并缩短提问内容，或选择[上下文窗口更大的模型](olares-router.md#查看上下文长度)。

## 如何检查模型和沙盒设置？

如果 OpenClaw 使用的模型与你预期的不同，或无法执行命令，请从启动台打开 **OpenClaw CLI (SSH)**，依次运行以下命令。

1. 查看 OpenClaw 默认使用的模型。全新安装时，`olares/default-chat` 对应 Router 中为 `default-chat` 选择的模型。

   ```bash
   openclaw config get agents.defaults.model.primary
   ```

2. 查看 OpenClaw 在什么环境中执行命令。Olares 上默认的沙盒后端为 `ssh`。

   ```bash
   openclaw config get agents.defaults.sandbox.backend
   ```

3. 检查配置文件是否有误。

   ```bash
   openclaw config validate
   ```

## 为什么 OpenClaw 在对话中无法使用某个工具？

沙盒设置决定了 OpenClaw 可以使用哪些工具。从 chart 3.0.2 开始，沙盒默认允许使用 `web_search`、`web_fetch`、`memory_search` 和 `memory_get`。升级时会保留自定义的权限设置。

1. 从启动台打开 **OpenClaw CLI (SSH)**，查看沙盒权限。

   ```bash
   openclaw sandbox explain
   ```

2. 在输出中查找工具 ID。

   - 如果工具列在 `deny` 下，即使把它添加到 `allow`，禁止规则也仍然生效。
   - 如果两个列表中都没有该工具，可以[允许在沙盒中使用它](openclaw-sandbox-tools.md#允许在沙盒中使用工具)。
   - 如果沙盒已允许使用该工具，请检查模型是否支持它，以及工具是否已配置好。例如，使用 `web_search` 前需要[配置搜索服务](openclaw-web-access.md)。

## 为什么 OpenClaw 提示输入 Gateway 令牌？

从启动台打开新版 OpenClaw 时，应用会使用你的 Olares 账号自动连接 Gateway。

在应用市场打开应用详情页，查看 **Chart 版本**。

- **Chart 3.x.x**：确认已登录 Olares，然后从启动台重新打开 **OpenClaw**。不要把令牌粘贴到对话中。
- **Chart 1.x.x 或 2.x.x**：按[旧版教程的设备配对步骤](openclaw-legacy/openclaw.md#步骤-3-配对设备)操作。

## 为什么浏览器能连接，移动客户端却无法连接？

从启动台打开 OpenClaw 时，Gateway 会使用你的 Olares 登录信息。移动客户端可能需要其他连接方式。[移动客户端配对教程](openclaw-mobile.md)适用于 OpenClaw (Legacy)。请勿为了在新版中沿用旧版的配对步骤而更改 Gateway 认证方式或开放 Gateway 端口。

## 为什么 OpenClaw CLI (SSH) 返回 503 错误？

如果可以正常对话，但终端返回 `503` 错误，请退出 Olares 账号后重新登录，再从启动台打开 **OpenClaw CLI (SSH)**。

如果问题仍然存在，请管理员检查应用入口服务能否解析应用域名，并通过 HTTPS 访问该应用。

## 如何重启 OpenClaw Gateway？

部分配置更改需要重启 Gateway 才能生效。重启期间，对话连接可能会短暂中断，终端和 SSH 沙盒仍保持运行。

1. 等待当前任务完成，然后从启动台打开 **OpenClaw CLI (SSH)**。
2. 运行以下命令。

   ```bash
   openclaw gateway restart
   ```

3. 返回 **OpenClaw**，等状态显示为 **Connected** 后，发送一条消息，确认助手能正常回复。
