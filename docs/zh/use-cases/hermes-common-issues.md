---
outline: [2, 3]
description: 查看 Hermes Agent 的模型和沙盒设置，修改配置文件，并排查对话无回复、网页终端报错、网关重启、Discord 配对及 Gateway API 访问问题。
head:
  - - meta
    - name: keywords
      content: Olares, Hermes Agent, 故障排查, 网关, Gateway API, 常见问题
app_version: "3.0.1"
doc_version: "1.1"
doc_updated: "2026-12-31"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/hermes-common-issues.md)为准。
:::

# Hermes Agent 常见问题

本文汇总了在 Olares 上使用 Hermes Agent 时的常见问题及解决方法。

如果这里没有列出你遇到的问题，请参阅 [Hermes Agent 官方文档](https://hermes-agent.nousresearch.com/docs/)。

## 为什么 Hermes 在新对话中没有回复？

如果你使用的是 **Default Chat**，请先在 Router 中检查模型是否可用。

1. 打开 Router，进入 **Default models**，找到 `default-chat`。
2. 如果当前模型不可用，等待模型启动，或[选择一个正在运行的模型](olares-router.md#选择系统默认名)。更换 `default-chat` 对应的模型会影响所有使用它的应用。
3. 等状态变为 **Callable** 后，返回 Hermes 重新发送消息。

## 如何查看 Hermes 使用的默认模型？

1. 在 Hermes 对话中展开右侧边栏，点击 **+**，选择 **Terminal**。
2. 运行以下命令，查看默认模型。

   ```bash
   hermes config get model.default
   ```

3. 如果输出为默认值 `default-chat`，打开 Router，进入 **Default models**，查看 `default-chat` 对应的模型。

## 为什么网页终端会报 503 错误？

如果你可以正常与 Hermes 对话，但网页终端返回 `503` 错误，请退出 Olares 账号，重新登录后从启动台再次打开 Hermes Agent。

如果问题仍然存在，请联系管理员，确认应用的 Ingress 服务能否正常解析应用域名并通过 HTTPS 访问该域名。

## 为什么 Hermes 用不了我在网页终端中安装的工具？

网页终端和 Hermes 执行命令的沙盒是两个独立的环境。在网页终端中安装的工具不一定能在沙盒中使用。

1. 在 Hermes 对话中展开右侧边栏，点击 **+**，选择 **Terminal**。
2. 运行以下命令，查看 Hermes 的命令执行环境。

   ```bash
   hermes config get terminal.backend
   ```

   请保留默认值 `ssh`，让 Hermes 在沙盒中执行命令。

3. 回到对话，让 Hermes 在沙盒中检查工具是否可用。例如，要检查 Homebrew，发送以下消息。

   > 请在沙盒中运行 `brew --version`，把输出发给我。

4. 查看 Hermes 的回复。如果输出中有 Homebrew 的版本号，说明沙盒中可以使用 Homebrew。

## 如何查看和修改 Hermes 的配置文件？

1. 在 Hermes 对话中展开右侧边栏，点击 **+**，选择 **Terminal**。
2. 运行 `hermes config path`，查看配置文件路径。
3. 打开该路径下的文件，查看当前配置。
4. 如需修改，先备份配置文件，再运行 `hermes config edit` 编辑并保存配置。
5. 运行 `hermes config check` 检查配置。如果发现问题，请根据提示修改后再次检查。

## 如何重启 Hermes 网关？

1. 在对话中展开右侧边栏，点击 **+**，选择 **Terminal**。
2. 运行以下命令。

   ```bash
   hermes gateway restart
   ```

3. 等待 Hermes 显示 **Connected**。如需继续使用终端，重新打开 **Terminal**。

:::details 如何在网关重启时保持终端会话运行
如果脚本处理文件需要较长时间，可以在 `tmux` 会话中启动脚本。这样，重启网关时脚本也能继续运行。

1. 开始任务前，在 **Terminal** 中运行 `tmux new -As work`。
2. 在该会话中启动任务。
3. 网关重启后，打开新终端并运行 `tmux attach -t work`，返回原来的会话。如果找不到会话，运行 `tmux ls` 核对会话名称。

重启或升级整个应用可能会结束该会话。
:::

## 在 Discord 中收到配对码怎么办？

如果机器人发来了配对码，请在 Hermes Agent 中批准你的 Discord 账号发起的配对请求。

1. 在 Hermes Agent 中打开 **Terminal**，运行以下命令查看待处理的配对请求。

   ```bash
   hermes pairing list
   ```

2. 确认待处理的请求来自你的 Discord 账号。
3. 运行以下命令。将 `CODE` 替换为机器人发来的配对码。

   ```bash
   hermes pairing approve discord CODE
   ```

4. 返回 Discord，再给机器人发一条私信。

## 为什么设置了 API 密钥后仍无法使用 Gateway API？

Gateway API 默认关闭，只设置密钥不会开启服务。如果你之前使用的是 **Hermes Agent (Legacy)**，旧版的 `HERMES_API_SERVER_KEY` 设置不适用于新版应用。

1. 打开 Olares 设置，进入**应用** > **Hermes Agent** > **管理环境变量**。
2. 确认 `GATEWAY_CHAT_KEY` 由 64 个随机十六进制字符组成，且 `API_SERVER_ENABLED` 的值为 `true`。如需修改，请参阅[开启 Gateway API](hermes.md#第-1-步-开启-gateway-api)。
3. 确认客户端使用的密钥与 `GATEWAY_CHAT_KEY` 完全一致。
