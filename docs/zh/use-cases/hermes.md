---
outline: [2, 3]
description: 在 Olares 上安装 Hermes Agent，通过浏览器、终端或 Discord 对话，使用子代理处理复杂任务，创建可复用的技能，并通过 Gateway API 连接其他应用。
head:
  - - meta
    - name: keywords
      content: Olares, Hermes Agent, Glimmer, Router, 子代理, 技能, Discord, Gateway API, Open WebUI
app_version: "3.0.0"
doc_version: "1.0"
doc_updated: "2026-12-25"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/hermes.md)为准。
:::

# 在 Olares 上使用 Hermes Agent

Hermes Agent 是 Nous Research 开发的 AI 助手，能把你的指令转化为实际行动，包括执行命令、分析文件、让子代理分工处理复杂任务，以及保存可复用的技能。

在 Olares 上，Hermes Agent 使用 Router 的默认聊天模型，你可以直接在浏览器中对话，无需填写模型 API 密钥。你还可以通过内置的 Olares 技能在对话中管理 Olares 设备，或通过兼容 OpenAI 的 Gateway API 连接其他应用。

:::warning 新版与旧版
本文适用于新版 **Hermes Agent**（chart 3.x.x）。你可以在应用市场的应用详情页查看 **Chart 版本**。

- 如果你使用的是 **Hermes Agent (Legacy)**（chart 2.x.x），请参阅[旧版教程](hermes-legacy.md)。更早的旧版应用（chart 1.x.x）可能仍显示为 **Hermes Agent**。
- 如果要将数据从旧版迁移到 Hermes Agent，请参阅[迁移指南](hermes-migration.md)。
:::

## 学习目标

- 在 Olares 上安装 Hermes Agent。
- 通过浏览器、终端或 Discord 机器人与 Hermes 对话。
- 查看子代理的任务进度和执行结果。
- 将常用的操作流程保存为技能，在新对话中复用。
- 将 Hermes Agent 接入 Open WebUI 等其他应用。

## 前提条件

<span id="配置-hermes-agent"></span>
<span id="第-2-步-运行设置向导"></span>

开始前，请确保满足以下条件。

- Olares 1.12.8 或更高版本。
- 一个上下文窗口至少为 64K token 的聊天模型。在 [Router](olares-router.md#选择系统默认名) 中将其设为 `default-chat`。本文使用以下本地模型。

  | 模型类型 | 模型 | 获取方式 |
  | :--- | :--- | :--- |
  | 聊天 | [Glimmer 1.5 NVFP4 (Basalt)](https://www.olares.com/market/app/market.olares/basaltmuseglimmer15nvfp4) | 从应用市场安装 |

  :::tip 默认聊天模型
  在 Router 的 **Default models** 页面，只要 `default-chat` 显示为 **Callable**，Hermes 就可以使用该名称对应的兼容模型。更换默认模型会影响所有使用它的应用。
  :::

## 安装 Hermes Agent

1. 打开应用市场，搜索“Hermes Agent”。
2. 选择 chart 版本为 3.x.x 的 **Hermes Agent**。
3. 点击**获取**，再点击**安装**，等待安装完成。

## 与 Hermes Agent 对话

你可以直接在浏览器中与 Hermes 对话。如果习惯使用命令行，也可以在终端里聊天。要在其他设备上与 Hermes 对话，可以接入 Discord 机器人。

### 方式一：在浏览器中对话

首次对话时，你可以确认 Hermes 能否使用你在 Router 中设置的模型回复消息。

1. 从启动台打开 **Hermes Agent**。
2. 在 **Chats** 中点击 **New chat**。
3. 确认底部消息输入框中已选中 **Default Chat**。Hermes 会使用你在 Router 中为 `default-chat` 指定的模型。
4. 和 Hermes 打个招呼，或问一个你感兴趣的问题。

   ![Hermes Agent 首次对话界面，左侧显示 New chat，输入框中选中了 Default Chat，聊天区显示 Hermes 的回复](/images/manual/use-cases/hermes-first-chat.jpg#bordered)

<span id="方式-a-在文本用户界面中对话"></span>

### 方式二：在终端中对话

如果你更喜欢在终端里聊天，可以直接使用 Hermes 的文本用户界面（TUI），无需额外配置。

1. 在对话中展开右侧边栏，点击 **+**，选择 **Terminal**。
2. 输入 `hermes` 并按回车键，在当前终端中进入 TUI。
3. 输入消息并按回车键发送。例如，你可以让 Hermes 检查剩余磁盘空间。

   > 你的沙盒里有足够的空间处理一个 2 GB 的文件吗？

   ![中间是浏览器对话，右侧终端里显示了关于剩余磁盘空间的提问](/images/manual/use-cases/hermes-terminal-chat.jpg#bordered)

4. 输入 `/exit` 并按回车键，退出 TUI，返回命令行。

:::details 继续之前的对话
你可以在 **Chats** 中找到终端里的对话。点击 **Search chats**，输入对话中的关键词，然后在搜索结果中选择对应的对话。

要在终端中继续对话，先运行 `hermes sessions list` 找到会话 ID，再运行以下命令。将 `SESSION_ID` 替换为对应的会话 ID。

```bash
hermes chat --resume SESSION_ID
```
:::

### 方式三：通过 Discord 远程对话

将 Hermes Agent 接入 Discord 机器人后，你就可以通过 Discord 远程与助手对话。你需要一个 Discord 账号，并且有权向服务器添加机器人。

#### 第 1 步：创建 Discord 机器人

1. 使用 Discord 账号登录 [Discord 开发者门户](https://discord.com/developers/home)。
2. 在左侧边栏选择 **Applications**，然后点击 **New Application**。

    ![在 Discord 开发者门户中新建应用](/images/manual/use-cases/hermes-new-app.png#bordered)

3. 输入应用名称，同意相关条款，然后点击 **Create**。

    ![创建 Discord 应用](/images/manual/use-cases/hermes-create-app.png#bordered){width=40%}

4. 在左侧边栏选择 **Bot**。
5. 向下滚动到 **Privileged Gateway Intents**，开启以下三个选项。

    - Presence Intent
    - Server Members Intent
    - Message Content Intent

    ![开启三个特权网关选项](/images/manual/use-cases/hermes-privileged-gateway-intents.png#bordered)

6. 点击 **Save Changes**。
7. 向上滚动到 **Token**，点击 **Reset Token**，复制新生成的机器人令牌。第 3 步配置消息平台时会用到这个令牌。

    ![重置机器人令牌](/images/manual/use-cases/hermes-reset-token.jpg#bordered)

#### 第 2 步：邀请机器人加入服务器

1. 在左侧边栏选择 **OAuth2**，找到 **OAuth2 URL Generator**。

    a. 在 **Scopes** 中勾选 **bot** 和 **applications.commands**。

    ![在 OAuth2 URL 生成器中选择授权范围](/images/manual/use-cases/hermes-oauth21.jpg#bordered)

    b. 向下滚动到 **Bot Permissions**，按下图勾选权限。你可以稍后调整这些设置。

    ![设置机器人权限](/images/manual/use-cases/hermes-bot-permissions.jpg#bordered)

2. 复制页面底部的 **Generated URL**。
3. 在浏览器的新标签页中打开该网址，在 **Add to server** 中选择你的 Discord 服务器，点击 **Continue**，再点击 **Authorize**。

    ![选择要添加机器人的 Discord 服务器](/images/manual/use-cases/hermes-add-bot.png#bordered){width=50%}

    授权完成后，机器人就会加入你的服务器。

    ![机器人已加入服务器](/images/manual/use-cases/hermes-bot-added.png#bordered)

#### 第 3 步：配置消息平台

通过 Hermes 网关连接 Discord 机器人，并指定谁可以与助手对话。

1. 在 Hermes 的对话中展开右侧边栏，点击 **+**，选择 **Terminal**。运行以下命令启动配置向导。

   ```bash
   hermes gateway setup
   ```

2. 选择 **Discord** 作为消息平台。
3. 按照提示配置机器人。

   - **Discord bot token**：粘贴第 1 步中生成的机器人令牌。
   - **Allow yourself**：确认显示的是你的 Discord 账号，按回车键允许该账号使用机器人。将 **Other allowed users** 留空。
   - （可选）**Home channel ID**：填写用于接收 Hermes 定时任务结果和通知的 Discord 频道 ID。

4. 选择 **Done**。
5. 如果看到 **Restart the gateway to pick up changes**，输入 `y`。重启网关会断开网页终端的连接。等待 Hermes 显示 **Connected**。

#### 第 4 步：在 Discord 中与 Hermes Agent 对话

机器人上线后，你就可以直接在 Discord 中与 Hermes Agent 对话。

1. 在 Discord 服务器的成员列表中找到机器人。绿色状态图标表示机器人已上线。
2. 打开机器人的个人资料，给它发送消息。如果在频道里聊天，请先 @ 机器人。

## 使用子代理完成复杂任务

如果一项任务可以拆成几个相互独立的部分，Hermes 可以让子代理同时处理，再将结果汇总到一条回复中。Hermes 会自行判断是否需要子代理，你也可以指定要委派的任务。

下面以家庭旅行为例，让 Hermes 比较意大利的三座城市，帮你选择合适的旅行目的地。

1. 在浏览器中打开 Hermes Agent，进入 **Chats**，点击 **New chat**。
2. 发送以下消息。

   ```text
   我们一家打算今年 10 月去意大利玩三天，只能选一座城市。
   罗马、佛罗伦萨和威尼斯，选哪座更合适？我们喜欢艺术和当地美食，希望少走路。

   请分别调研这三座城市，为每座城市安排三天的行程，
   推荐交通方便的住宿地点，列出景点之间的通行时间和门票价格。
   请在官网核对开放日期和票价，附上链接。
   最后比较三份行程，推荐最适合我们的一份。
   ```

3. 如果 Hermes 将调研任务委派给了子代理，点击消息输入框上方的子代理数量。在本例中，点击 **3 Subagents** 即可查看三座城市各自的调研任务。

   ![展开 3 Subagents 后，可看到三个子代理分别在调研罗马、佛罗伦萨和威尼斯](/images/manual/use-cases/hermes-subagents-italy.png#bordered)

4. 在对话中查看行程对比和推荐结果。要查看每个子代理的调研报告，展开 **Subagent Tasks Completed**。

## 创建和复用技能

如果你经常处理同类任务，可以把操作步骤和个人偏好保存为技能。在新对话中，Hermes 可以根据你的需求自动加载相应的技能。你也可以直接指定技能名称。

在[上一个例子](#使用子代理完成复杂任务)中，你让 Hermes 比较了意大利的三座城市。接下来，将这套旅行规划流程保存为技能，再用它规划西班牙之旅，无需再次说明旅行偏好。

1. 在刚才的对话中，让 Hermes 把规划步骤和旅行偏好保存为技能。

   ```text
   请把这次规划旅行的流程保存为一个名为 family-trip-planner 的技能。
   记住我们喜欢艺术和当地美食，希望少走路。
   以后我们一家出游时，用这个技能帮我们比较目的地，推荐合适的行程。
   ```

2. 等 Hermes 确认已保存技能后，点击 **New chat**。
3. 让 Hermes 帮你选择下一次旅行的目的地。

   ```text
   我们一家打算去西班牙玩四天。
   马德里、巴塞罗那和塞维利亚，去哪座城市更合适？
   ```

4. 要确认 Hermes 是否使用了这个技能，展开第一条回复上方的 **Worked for**，查看其中是否有 **Loaded skill: family-trip-planner**。

   ![Hermes 在新的西班牙旅行对话中加载 family-trip-planner，并沿用了艺术、美食和少走路的偏好](/images/manual/use-cases/hermes-reuse-skill.png#bordered)

5. 查看推荐的行程，确认 Hermes 是否考虑了你之前保存的旅行偏好。

### 在终端中安装技能和启用插件

在 **Terminal** 中运行 `hermes skills list` 查看已安装的技能。要查找其他技能，将 `TOPIC` 替换为关键词，再将 `SKILL_ID` 替换为搜索结果中的技能 ID。先查看技能内容，确认可信后再安装。

```bash
hermes skills search TOPIC
hermes skills inspect SKILL_ID
hermes skills install SKILL_ID
```

全新安装时，Google Gemini、Hermes Mobile、QQ Bot 和 Weixin 默认禁用。以 QQ Bot 为例，运行 `hermes plugins install qqbot --enable` 安装并启用插件，再运行 `hermes plugins list` 确认状态。你还需要单独配置机器人账号。

:::details 检查模型和沙盒配置
运行 `hermes config get model.default` 和 `hermes config get terminal.backend`，默认值分别为 `default-chat` 和 `ssh`。保留 `ssh`，让助手在沙盒中执行命令。网页终端和沙盒是两个独立的环境。要检查沙盒里的 Homebrew，请让助手执行 `brew --version`。

运行 `hermes config path` 查看配置文件路径，运行 `hermes config check` 检查配置。使用 `hermes config edit` 编辑前，请先备份配置文件。
:::

## 将 Hermes Agent 接入其他应用

Hermes Agent 提供兼容 OpenAI 的 Gateway API，让你可以在其他应用里与 Hermes 对话。

下面以 Open WebUI 0.14.2 为例，介绍如何将 Hermes 添加到模型列表。Open WebUI 和 Hermes Agent 需安装在同一台 Olares 设备上，你还需要有 Open WebUI 的管理员权限。

### 第 1 步：开启 Gateway API

Gateway API 默认关闭。开启时设置的密钥，稍后还要填到 Open WebUI 中。

1. 使用密码管理器生成并保存一个由 64 个随机十六进制字符（0–9、a–f 或 A–F）组成的密钥。
2. 打开 Olares 设置，进入**应用** > **Hermes Agent** > **管理环境变量**。
3. 点击 `GATEWAY_CHAT_KEY` 旁的 <i class="material-symbols-outlined">edit_square</i>，粘贴密钥，点击**确认**。
4. 点击 `API_SERVER_ENABLED` 旁的 <i class="material-symbols-outlined">edit_square</i>，在下拉列表中选择 `true`，点击**确认**。
5. 点击**应用**，等待 Hermes Agent 重启。

:::details 关闭 Gateway API
1. 打开 Olares 设置，进入**应用** > **Hermes Agent** > **管理环境变量**。
2. 将 `API_SERVER_ENABLED` 设为 `false`，点击**确认**。
3. 点击**应用**。
:::

### 第 2 步：获取 Gateway API 的端点地址

1. 打开 Olares 设置，进入**应用** > **Hermes Agent**。
2. 在**入口**下，点击 **Hermes Gateway API**。
3. 在**端点配置**中复制**端点**地址。

### 第 3 步：连接 Open WebUI

在 Open WebUI 中填写 Gateway API 的端点地址和密钥，让 Open WebUI 能找到 Hermes 并向它发送消息。

:::warning
任何有权在 Open WebUI 中使用此连接的人都可以让 Hermes 调用工具。如果你已登录 Olares CLI，这些工具可以使用你的 Olares 账号权限。
:::

1. 在 Open WebUI 中点击头像，选择 **Settings**。
2. 在 **Admin** 下，进入 **AI** > **Connections**。
3. 点击搜索框右侧的 <i class="material-symbols-outlined">add</i>（**Add Connection**），选择 **OpenAI-Compatible (Chat Completions)**。
4. 在 **Add Connection** 对话框中配置以下选项。
   - **API Base URL**：粘贴第 2 步复制的端点地址，在末尾加上 `/v1`，例如 `https://baf3d7172.olaresdemo.olares.com/v1`。
   - **Auth**：保留 **Bearer**，在旁边的 **API Key** 中粘贴第 1 步保存的密钥。
   - **API Type**：保留 **Chat Completions**。
5. 点击地址旁的 <i class="material-symbols-outlined">refresh</i>（**Verify Connection**）验证连接。
6. 看到 **Server connection verified** 后，在对话框中点击 **Save**。
7. 回到 **Connections** 页面，再次点击 **Save**。
8. 点击 **Back** 返回聊天界面，确认模型列表中已选中 **hermes-agent**。现在就可以和 Hermes 对话了。

:::details OpenAI: Network Problem
检查以下设置，然后再次点击 **Verify Connection**。

- 在 Olares 设置中，按照[第 1 步](#第-1-步-开启-gateway-api)检查 Hermes Agent 的 `API_SERVER_ENABLED` 是否为 `true`。
- 在 Open WebUI 中，确认 **API Base URL** 填写的是 [Hermes Gateway API 的端点地址](#第-2-步-获取-gateway-api-的端点地址)，且末尾已加上 `/v1`。
- 将 **Auth** 设为 **Bearer**，确认 **API Key** 与 `GATEWAY_CHAT_KEY` 完全一致。

如果聊天回复中出现 `401 Authorization Required`，请检查 API 密钥。如果出现 `404 Not Found`，请检查端点地址，并确认已开启 Gateway API。
:::

## 后续步骤

- <span id="使用-hermes-agent-处理文件"></span>[处理文件](hermes-files.md)，分析上传的文件或 Olares 上已有的文件。
- <span id="用-hermes-agent-管理-olares"></span>[使用 Hermes Agent 管理 Olares](hermes-olares-skills.md)，查看应用状态和资源使用情况。
- <span id="通过-ssh-管理内网主机"></span>[通过 SSH 管理局域网主机](hermes-ssh.md)，在其他电脑上运行命令。
- <span id="常见问题"></span>使用 Hermes Agent 时遇到问题，可以查看[常见问题](hermes-common-issues.md)。

## 了解更多

- [CLI 界面](https://hermes-agent.nousresearch.com/docs/user-guide/cli)：了解终端中的高级命令。
- [消息平台](https://hermes-agent.nousresearch.com/docs/user-guide/messaging/)：将 Hermes 接入 Slack、Telegram 等平台。
- [技能系统](https://hermes-agent.nousresearch.com/docs/user-guide/features/skills)：安装和管理技能。
- [工具与工具集](https://hermes-agent.nousresearch.com/docs/user-guide/features/tools)：选择 Hermes 可以使用的工具。
- [在 Discord 中创建服务器](https://support.discord.com/hc/en-us/articles/204849977-How-do-I-create-a-server)：为机器人创建服务器。
- [查找 Discord ID](https://support.discord.com/hc/en-us/articles/206346498-Where-can-I-find-my-User-Server-Message-ID)：获取用户、服务器和频道 ID。
