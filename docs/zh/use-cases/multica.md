---
outline: [2, 3]
description: 在 Olares 上安装 Multica，连接 Mac 上的 Codex CLI，让智能体把用户反馈整理成便于工程师排查的问题单。
head:
  - - meta
    - name: keywords
      content: "Olares, Multica, Codex CLI, 问题跟踪, 缺陷分析, AI 智能体, 运行端"
app_version: "0.1.5"
doc_version: "1.0"
doc_updated: "2026-12-14"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/multica.md)为准。
:::

# 在 Olares 上用 Multica 和 Codex 整理缺陷报告

用户反馈，购物车里的商品数量有时会翻倍。工程师着手排查前，需要先弄清楚用户做过哪些操作，还有哪些信息需要追问。

Multica 在 Olares 上保存问题单、评论和任务执行记录。本例中，你会把 Mac 连接到 Multica，作为运行 Codex 的设备。接着，你会创建一个智能体，让它整理用户反馈。整个过程无需连接代码仓库。

## 学习目标

- 将运行 Codex CLI 的 Mac 连接到 Olares 上的 Multica 工作区。
- 创建智能体，为它设置整理缺陷报告的指令。
- 将问题单分派给智能体，并在问题单的时间线上核对处理结果。

## 前提条件

- Olares 1.12.7 或更高版本，且系统已配置好用于发送登录验证码的 SMTP 服务。可在**设置** > **高级** > **系统环境变量**中检查以 `OLARES_USER_SMTP_` 开头的变量。
- 一台已安装 Homebrew 和 LarePass 桌面端的 Mac，且已登录 Codex CLI。在终端中运行 `codex`，确认能正常打开后退出 Codex。
- 一个可以接收验证码的邮箱。

## 安装 Multica 并创建工作区

1. 打开应用市场，搜索「Multica」，点击**获取**，再点击**安装**。
2. 首次登录前，保持 **ALLOW_SIGNUP** 和 **USE_SYSTEM_SMTP_SETTINGS** 启用，完成安装。
3. 打开 Multica，输入邮箱地址，使用邮件中的验证码登录。
4. 按提示创建工作区。本例使用 `Product support` 作为工作区名称。如果已加入工作区，也可以直接切换到该工作区。

## 将 Mac 连接到 Multica

### 获取两个入口的地址

Multica 的两个入口均使用内部访问方式。在 Mac 上登录 LarePass，按下方桌面端的说明开启专用网络。智能体执行任务期间，请保持连接。

<!--@include: ../reusables/larepass-vpn.md#enable-larepass-vpn-->

在 Olares 中，进入**设置** > **应用** > **Multica** > **入口**。分别打开以下两个入口，复制各自的端点地址。

| 入口 | Multica CLI 配置项 | 用途 |
| --- | --- | --- |
| **Multica API** | `server_url` | CLI 和守护进程通过该地址登录并接收任务。 |
| **Multica** | `app_url` | 通过链接在浏览器中打开工作区。 |

### 在终端中登录

1. 在 Mac 上打开一个新的终端窗口，安装 Multica CLI。

   ```bash
   brew install multica-ai/tap/multica
   multica version
   ```

2. 将以下两个示例地址替换为刚才复制的完整 HTTPS 地址。登录前，在同一终端窗口中执行以下命令，更新当前 Multica CLI 的配置。

   ```bash
   multica config set server_url "https://api.example.com"
   multica config set app_url "https://web.example.com"
   ```

3. 打开 Olares 上的 Multica 网页，进入 **Settings** > **API Token**。创建个人访问令牌，取名为 `Support Mac`，并选择有效期。完整令牌只显示一次，请在关闭对话框前复制。
4. 运行登录命令，在终端提示输入令牌时粘贴。粘贴时请避免他人看到终端内容。

   ```bash
   multica login --token=
   multica auth status
   ```

5. 确认账号正确，服务器地址与 **Multica API** 的端点地址一致。如果你加入了多个工作区，创建智能体前请先在网页中切换到目标工作区。

### 启动运行端

在前台启动守护进程，保持终端窗口打开。

```bash
multica daemon start --foreground
```

在 Multica 中，进入 **Team** > **Runtimes**，等待你的 Mac 显示为 **Online**。点击这台 Mac，确认列表中有 Codex。守护进程会在这台 Mac 上执行分派的任务，任务完成前请避免电脑进入睡眠。

## 创建整理缺陷报告的智能体

1. 打开 **Team** > **All agents**，点击 **New agent**。
2. 在刚连接的 Mac 下选择 Codex。
3. 在 **Name** 中输入 `Bug triage`，在 **Instructions** 中填写以下指令。

   ```text
   只根据问题描述和评论整理信息。把用户报告的事实和推测分开。
   列出用户实际执行的操作、预期结果、实际结果，以及最多三个需要追问的问题。
   缺失的信息标为“未知”。将整理结果作为评论发到问题单中。不要修改文件或运行测试。
   ```

4. 选择 Codex 可用的模型。将 **Access** 保持为 **Only me**，点击 **Create agent**。

## 分派问题单并核对结果

1. 点击 **New issue**。在 **Create with agent** 模式下，从 **Created by** 中选择 **Bug triage**。
2. 粘贴以下示例并提交。

   ```text
   请整理以下用户反馈，在问题单中留言，供客服跟进。

   我用手机把一个马克杯加进购物车。页面反应很慢，我就又点了一次“加入购物车”。
   购物车里显示有两个马克杯，但我只想买一个。昨天出现过两次，今天又遇不到了。
   ```

3. 打开新建的问题单，确认负责人是 **Bug triage**。智能体开始执行后，问题单状态会变为 **In Progress**。点击 **Execution log** 查看执行过程。
4. 阅读智能体的评论，检查它是否保留了用户第二次点击的操作，以及问题偶尔出现的情况。用户没有说明使用了哪款浏览器，也没有说第一次点击后购物车显示几个杯子。重复发送网络请求只是一种可能的解释。
5. 如果智能体把推测当成了事实，在评论中提及 `@Bug triage`，请它把证据和推测分开。核对修订后的评论，再把问题单交给工程师。

完成后，在运行守护进程的终端中按 **Ctrl+C** 断开这台 Mac 的连接。需要继续接收任务时，再次启动守护进程即可。

## 常见问题

### 为什么没收到登录验证码？

检查垃圾邮件文件夹，确认 **USE_SYSTEM_SMTP_SETTINGS** 已启用。在 Olares 中，确认 `OLARES_USER_SMTP_ENABLED` 为 `true`，并核对 SMTP 服务器、端口、账号、密码和发件地址是否符合邮件服务商的要求。修正配置后重新获取验证码。

### 为什么网页能打开，CLI 却无法登录？

检查 Mac 上的 LarePass 专用网络连接。确认 `server_url` 使用的是 **Multica API** 的端点地址。如果误填了网页入口地址，CLI 请求会被发到网页服务。修正地址后，重新运行 `multica login --token=`。

### 为什么运行端没有列出 Codex？

另开一个终端窗口，运行 `command -v codex`。如果没有输出路径，请检查 Codex 的安装位置和终端的 `PATH` 设置。确认可以启动 Codex 后，在该终端中重启 Multica 守护进程，再次查看 **Team** > **Runtimes**。

## 了解更多

- [安装 Multica CLI（英文）](https://github.com/multica-ai/multica/blob/v0.14.3/CLI_INSTALL.md)
- [创建和配置智能体（英文）](https://multica.ai/docs/agents-create)
- [Multica 使用教程（英文）](https://multica.ai/docs/tutorial)
