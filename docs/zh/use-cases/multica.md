---
outline: [2, 3]
description: 在 Olares 上配置 Multica，连接运行在 Olares 或自己电脑上的 Claude Code、Codex CLI，并选择模型服务。
head:
  - - meta
    - name: keywords
      content: "Olares, Multica, Claude Code, Codex CLI, 模型服务商, runtime"
app_version: "0.1.5"
doc_version: "2.0"
doc_updated: "2026-12-16"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/multica.md)为准。
:::

# 在 Olares 上配置 Multica

Multica 是一个供团队成员和 AI 智能体共同使用的工作空间。你可以与智能体聊天、向它分配任务，并在工作空间中查看进度和结果。

## 安装并登录

Multica 需要 Olares 1.12.7 或更高版本。

1. 在 Olares [系统环境变量](../manual/manage-system-env.md)中配置 [SMTP](../developer/develop/app-env-vars.md#smtp-设置)，用于发送登录验证码。Multica 默认使用这些设置。
2. 从 Market 安装 Multica。
3. 打开 Multica，输入邮箱收到的验证码登录。按照提示[创建工作空间](https://multica.ai/docs/workspaces)，或打开已加入的工作空间。

## 选择任务运行位置

Multica 中的一个 runtime 对应一个运行环境及其中的编程工具，例如 Claude Code 或 Codex CLI。Multica daemon 在该环境中运行，调用编程工具执行任务。

| 运行环境 | 准备编程工具 | 下文 Multica 命令的执行位置 |
| --- | --- | --- |
| Olares 应用 | 从 Market 安装 Claude Code 或 Codex CLI。 | 从 Launchpad 打开对应应用，使用它的网页终端。 |
| 自己的电脑 | 使用已安装的 Claude Code 或 Codex CLI，或参考[安装 AI 编程工具](https://multica.ai/docs/install-agent-runtime)。 | 使用电脑上的终端，并使用安装和配置编程工具的同一用户账号。 |

将 Multica daemon 安装并运行在所选工具的环境中。不同 Olares 应用的环境相互独立，在 Claude Code 应用中安装的 daemon 不会发现 Codex CLI 应用中的 Codex。

:::info 在自己的电脑上运行 runtime
连接 Multica CLI 前，在该电脑上[启用 LarePass VPN](../manual/larepass/private-network.md#在-larepass-中启用专用网络)，以访问 Multica 的内部 API 入口。任务运行期间，保持电脑唤醒和 VPN 连接。
:::

## 选择模型连接方式

Claude Code 和 Codex CLI 都可以连接运行在 Olares、自己电脑或云端的模型。在工具实际运行的环境中配置模型，已有可用连接可以继续使用。

| 编程工具 | Olares 应用配置 | 模型服务配置 |
| --- | --- | --- |
| Claude Code | [通过 Router 连接本地模型](claude-code.md#使用本地模型连接)或 [Claude 订阅](claude-code.md#使用-anthropic-订阅连接) | [Anthropic 账号或 API key](https://code.claude.com/docs/en/authentication#log-in-to-claude-code)，或[模型网关](https://code.claude.com/docs/en/llm-gateway-connect) |
| Codex CLI | [通过 Router 连接本地模型](codex-cli.md#使用本地模型连接)、[ChatGPT](codex-cli.md#使用-chatgpt-连接)或 [OpenAI API key](codex-cli.md#使用-openai-api-密钥连接) | [ChatGPT 或 OpenAI API key](https://developers.openai.com/codex/auth)，或[自定义模型服务](https://developers.openai.com/codex/config-advanced#custom-model-providers) |

:::info 通过 Router 使用本地或云端模型
使用 Router 的 `default-chat` 时，实际模型由 [**Default models** > **Chat**](olares-router.md#选择系统默认名) 决定，可以是本地模型，也可以是已接入 Router 的云端模型。
:::

## 将 runtime 连接到 Multica

使用[选择任务运行位置](#选择任务运行位置)中确定的终端。完成编程工具的登录或模型配置后，退出其对话界面，返回 shell。

### 安装并登录 CLI

1. 在编程工具所在的环境中安装 Multica CLI。在 Olares 应用的网页终端，或自己的 macOS/Linux 电脑终端中执行：

   ```bash
   curl -fsSL https://raw.githubusercontent.com/multica-ai/multica/main/scripts/install.sh | bash
   export PATH="$HOME/.local/bin:$PATH"
   multica version
   ```

   Windows 用户请使用 [Windows 安装步骤](https://multica.ai/docs/cli#installation)。

2. 在 Olares 中，打开**设置** > **应用** > **Multica** > **入口**。分别打开以下入口，复制其 **Endpoint**。

   | 入口 | CLI 配置项 |
   | --- | --- |
   | **Multica** | `app_url` |
   | **Multica API** | `server_url` |

3. 将示例 URL 替换为对应入口的完整 HTTPS 地址，然后在同一终端中执行：

   ```bash
   multica config set app_url "https://web.example.com"
   multica config set server_url "https://api.example.com"
   ```

4. 在 Olares 上的 Multica 中[创建个人访问令牌](https://multica.ai/docs/auth-tokens#personal-access-tokens)。关闭对话框前，复制完整令牌。
5. 返回终端，执行登录命令，按提示粘贴 Multica 令牌，然后检查账号和服务器地址：

   ```bash
   multica login --token=
   multica auth status
   ```

### 启动 runtime

1. 在同一环境中启动 daemon。将 `My runtime` 替换为便于识别的名称，例如 `Olares Claude Code` 或 `My Mac`。此示例每次执行一个任务。

   ```bash
   multica daemon start --device-name "My runtime" --max-concurrent-tasks 1
   multica daemon status
   ```

2. 在 Multica 中打开 **Runtimes**，找到刚才设置的设备名称，确认所选工具 Claude Code 或 Codex 显示为 **Online**。
3. 按照[创建和配置智能体](https://multica.ai/docs/agents-create#creation-flow)的步骤选择该 runtime。将 **Model** 留空，即可沿用工具已配置的默认模型。在这里选择模型会覆盖该智能体使用的模型名称。

:::tip 保持 runtime 可用
Daemon 默认在后台运行，可以关闭终端。重启所在的 Olares 应用或电脑会停止 daemon，需要重新执行启动命令。电脑上的自动启动配置参见[登录时启动](https://multica.ai/docs/daemon-runtimes#start-at-login)。
:::

## 常见问题

### 为什么收不到登录验证码？

先检查垃圾邮件。在 [Multica 的应用环境变量](../manual/olares/settings/manage-app-env.md#编辑应用专属变量)中，确认已启用 `USE_SYSTEM_SMTP_SETTINGS`。检查 `OLARES_USER_SMTP_ENABLED` 是否为 `true`，以及[系统 SMTP 设置](../developer/develop/app-env-vars.md#smtp-设置)是否与邮件服务商的配置一致。应用更改后，重新获取验证码。

### 为什么 CLI 登录失败？

检查 `server_url` 是否指向 **Multica API** 的 HTTPS 地址，令牌是否在 Olares 上的 Multica 中创建。Router 密钥或模型服务商的密钥不能替代 Multica 令牌。CLI 运行在自己电脑上时，检查 LarePass VPN 连接，再执行 `multica login --token=`。

### 为什么 Runtimes 中没有我的编程工具？

Daemon 必须运行在已安装并配置该工具的同一环境和用户账号下。按照[检查工具是否可被发现](https://multica.ai/docs/install-agent-runtime#confirm-the-daemon-can-find-the-command)的步骤排查，再在该环境中运行 `multica daemon restart`，重新检测工具。

### 为什么 runtime 离线了？

在安装 daemon 的终端中运行 `multica daemon status`，使用 `multica daemon logs -f` 查看日志。如果 daemon 已停止，重新执行[启动 runtime](#启动-runtime)中的命令。Runtime 在自己电脑上运行时，还需检查电脑是否唤醒、LarePass VPN 是否连接。

## 了解更多

- [与智能体聊天](https://multica.ai/docs/chat)
- [将任务分配给智能体](https://multica.ai/docs/assigning-issues)
- [通过 Squad 委派任务](https://multica.ai/docs/squads)
- [支持的编程工具及其模型来源](https://multica.ai/docs/providers#model-sources)
