---
outline: [2, 3]
title: 将 OpenClaw 接入 Discord
description: 在 Olares 上将 Discord 机器人连接到 OpenClaw，设置频道访问权限，并配对 Discord 账号，通过私信与助手对话。
head:
  - - meta
    - name: keywords
      content: Olares, OpenClaw, Discord 机器人, 服务器频道, 私信, 配对, 允许列表
app_version: "3.0.5"
doc_version: "1.0"
doc_updated: "2026-12-31"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/openclaw-integration.md)为准。
:::

# 将 OpenClaw 接入 Discord

将 OpenClaw 连接到 Discord 机器人后，你就可以通过 Discord 远程与助手对话。

如果你使用的是 **OpenClaw (Legacy)**，请参阅[旧版 Discord 接入教程](openclaw-legacy/openclaw-integration.md)。

## 学习目标

- 创建 Discord 机器人并生成 API 令牌。
- 邀请机器人加入你的 Discord 服务器，并授予所需权限。
- 将机器人连接到 OpenClaw，设置它可以访问的频道。
- 将 Discord 账号与机器人配对，通过 Discord 与 OpenClaw 对话。

## 前提条件

- Olares 1.12.8 或更高版本。
- 已安装 [OpenClaw](openclaw.md#安装-openclaw)，并能使用支持工具调用的模型[在浏览器中对话](openclaw.md#与-openclaw-对话)。
- 拥有 Discord 账号和一个[私人 Discord 服务器](https://support.discord.com/hc/en-us/articles/204849977-How-do-I-create-a-server)，并且有权在该服务器中添加机器人。

## 步骤 1：创建 Discord 机器人

在 Discord 开发者门户创建应用并生成令牌。连接机器人和 OpenClaw 时需要用到这个令牌。

1. 使用 Discord 账号登录 [Discord 开发者门户](https://discord.com/developers/applications)。
2. 点击 **New Application**。
3. 输入应用名称，勾选同意条款，然后点击 **Create**。
4. 在左侧边栏选择 **Bot**。
5. 向下滚动到 **Privileged Gateway Intents**，只开启 **Message Content Intent**。
6. 点击 **Save Changes**。
7. 向上滚动到 **Token**，点击 **Reset Token**。离开页面前，复制并保存生成的机器人令牌，供步骤 3 使用。

   ![在 Bot 页面重置令牌](/images/manual/use-cases/reset-token.png#bordered)

## 步骤 2：邀请机器人加入 Discord 服务器

使用 Discord 的 OAuth2 URL 生成器为机器人创建邀请链接。

1. 在左侧边栏选择 **OAuth2**，找到 **OAuth2 URL Generator**。

   a. 在 **Scopes** 下勾选 **bot** 和 **applications.commands**。前者用于将机器人添加到服务器，后者允许机器人注册斜杠命令。

   b. 在 **Bot Permissions** 下勾选 **View Channels**、**Send Messages** 和 **Read Message History**，让机器人可以查看服务器频道、回复消息并读取历史消息。

2. 复制页面底部的 **Generated URL**。
3. 在浏览器新标签页中打开该链接，从 **Add to server** 中选择你的 Discord 服务器，点击 **Continue**。
4. 查看机器人申请的权限，点击 **Authorize** 授权。

## 步骤 3：将机器人连接到 OpenClaw

机器人加入服务器后，使用它的令牌连接 OpenClaw，并指定它可以在哪些频道回复消息。

:::warning 在共享频道中使用机器人前
如果私信和共享频道使用同一个 OpenClaw 助手，它们会共用一个工作区。频道里的其他成员也可能通过机器人访问你的个人文件和已保存的记忆。

如果不希望他人访问你的个人数据，请为共享频道单独使用一个 OpenClaw 实例。
:::

1. 在 Discord 中[获取并保存服务器 ID 和频道 ID](https://support.discord.com/hc/en-us/articles/206346498-Where-can-I-find-my-User-Server-Message-ID)，稍后填入 OpenClaw 配置向导。

   a. 进入 **User Settings** > **Advanced**，开启 **Developer Mode**。

   b. 右键点击私人服务器的图标，选择 **Copy Server Info** > **Copy Server ID**。将服务器 ID 粘贴到文本编辑器中。

   c. 右键点击要使用机器人的文字频道，例如 **#general**，选择 **Copy Channel ID**。回到文本编辑器，在服务器 ID 后输入 `/`，再粘贴频道 ID。

2. 从启动台打开 **OpenClaw CLI (SSH)**。
3. 运行以下命令安装 Discord 插件。看到 **Proceed with installation** 时，输入 `y` 并按回车。

   ```bash
   openclaw plugins install @openclaw/discord
   ```

4. 启动消息渠道配置向导。

   ```bash
   openclaw configure --section channels
   ```

5. 选择 **Add or update channels**，然后选择 **Discord (Bot API)**，按下表完成设置。

   | 提示 | 选择或填写的内容 |
   |:---|:---|
   | **How do you want to provide this Discord bot token?** | 选择 **Enter Discord bot token**。 |
   | **Enter Discord bot token** | 粘贴[步骤 1](#步骤-1-创建-discord-机器人) 中保存的机器人令牌。 |
   | **Configure Discord channels access?** | 选择 **Yes**。 |
   | **Discord channels access** | 选择 **Allowlist (recommended)**。 |
   | **Discord channels allowlist** | 按 `服务器 ID/频道 ID` 的格式粘贴两个 ID，例如 `123456789012345678/987654321098765432`。 |
   | **Select a channel** | 选择列表底部的 **Finished**。 |
   | **Configure DM access policies now?** | 选择 **No**，保留默认的私信配对策略。 |
   | **Set up administration from your own chat account?** | 选择 **Skip for now**。与助手对话无需管理员权限。 |

6. 看到 `Configuration updated` 后，运行以下命令检查连接。

   ```bash
   openclaw channels status --probe
   ```

7. 在 Discord 所在行中确认机器人名称，并查看是否显示 `connected` 和 `works`。

## 步骤 4：将 Discord 账号与机器人配对

为确保安全，你需要先授权自己的 Discord 账号，才能通过私信与 OpenClaw 对话。

1. 打开 Discord，给机器人发一条私信。机器人会在回复中提供你的 Discord 用户 ID 和配对码。
2. 在 **OpenClaw CLI (SSH)** 中列出待批准的配对请求。

   ```bash
   openclaw pairing list discord
   ```

   找到 `Code` 和 `discordUserId` 分别与机器人回复中的配对码和用户 ID 一致的请求。

3. 运行以下命令批准配对请求。将 `PAIRING_CODE` 替换为机器人回复中的配对码。

   ```bash
   openclaw pairing approve discord PAIRING_CODE
   ```

4. 看到 `Approved discord sender` 后，返回 Discord，再次发送你的问题。现在你就可以在 Discord 中与助手对话了。

## 后续步骤

- [启用网页搜索](openclaw-web-access.md)
- [管理技能和插件](openclaw-skills.md)
