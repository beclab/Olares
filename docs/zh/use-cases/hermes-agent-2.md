---
outline: [2, 3]
title: Hermes Agent 2
description: 在 Olares 上使用 Hermes Agent 2 对话，配置 Discord、委派任务、管理技能和插件。
head:
  - - meta
    - name: keywords
      content: "Olares, Hermes Agent 2, Router, default-chat, SSH 沙盒, 网页终端"
app_version: "1.0.1"
doc_version: "5.0"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/hermes-agent-2.md)为准。
:::

# Hermes Agent 2 使用指南

用 Hermes Agent 规划聚会采购时，你可以在同一段对话里补充人数变化，让助手更新采购清单。全新安装的 Chart 1.0.1 会自动使用 Router 中的默认聊天模型。打开网页就能聊天，无需运行 `hermes setup` 或手填 API 密钥。[旧版教程](hermes.md)中的多个快捷方式已经合并为一个入口。

:::tip
本文适用于 **Hermes Agent 2**（`hermesagent2`）。安装后旧应用 `hermesagent` 仍然保留。需要带入旧数据时，请按下文主动迁移。
:::

## 学习目标

- 在 Router 中选择聊天模型并开始对话。
- 在同一段对话中补充信息，让助手更新结果。
- 找到网页终端，查看模型和命令执行设置。
- 连接 Discord，委派任务并管理技能和插件。

## 准备聊天模型

请使用 Olares 1.12.8 或更高版本，并准备一个 Router 可用的聊天模型。使用本地模型时，先安装[模型应用](llm-base-apps.md)，等待模型加载完成。

1. 从启动台打开 **Router**，进入 **Default models**。
2. 为 `default-chat` 选择已启动的模型，等待状态变为 **Callable**。如果当前模型已经可用，保留原选择即可。

请选择上下文窗口至少为 64K 的模型。

## 安装并打开 Hermes Agent

1. 在应用市场搜索 **Hermes Agent 2**，在详情页查看 **Chart version**。下文以全新安装 Chart 1.0.1 为例。
2. 点击**获取**，然后点击**安装**。等待启动台出现 Hermes Agent。
3. 打开 **Hermes Agent 2**，开始新对话。网页终端也在这个入口里。

:::warning
请只打开可信文件、执行可信代码。SSH 沙盒中的代码可以在 Hermes Agent 中代你执行操作。应用不会阻止沙盒连接内网服务。网页终端还可以读取凭据和修改配置。
:::

## 更新采购清单

在聊天框中发送下面的问题。

> 周六有 12 位客人，每位需要 2 瓶水。现有 8 瓶，还要买几瓶？

还需要买 16 瓶。留在这段对话里，接着问。

> 又来 3 位客人，其他条件不变。现在还要买几瓶？

现在还需要买 22 瓶。如果助手反过来询问原来的人数或库存，请确认两条消息发在同一段对话里。

## 查看当前设置

在聊天页展开右侧栏，点击 **+**，选择 **Terminal**，逐条运行以下命令。

```bash
hermes config get model.default
hermes config get terminal.backend
```

两条命令应分别显示 `default-chat` 和 `ssh`。保留 SSH 设置，让助手在沙盒中执行命令。按旧向导选择 **Local** 会改变命令的执行位置。

## 继续对话和委派任务

- 在网页侧栏重新打开已保存的对话。在终端中运行 `hermes chat` 也可以聊天，输入 `/exit` 返回命令行。已知终端会话 ID 时，将 `hermes chat --resume SESSION_ID` 中的 `SESSION_ID` 换成该 ID 即可继续。
- 运行 `hermes plugins list`，确认默认委派插件已启用。新建对话，让助手把一项只读任务交给子智能体，例如独立复核采购数量。授权修改前先查看子任务结果。仅收到普通回复无法确认委派已执行。

## 连接 Discord

1. 在 [Discord 开发者门户](https://discord.com/developers/applications)创建应用。在 **Bot** 页面开启读取消息内容所需的 Message Content Intent，妥善保存机器人令牌。
2. 在 **OAuth2** 页面选择机器人和应用命令两个授权范围，允许机器人在私人测试频道查看和发送消息。打开生成的链接，邀请它加入服务器。
3. 在 **Terminal** 中运行 `hermes gateway setup`，选择 Discord，在终端里输入令牌。将允许访问的账号限制为[你的 Discord 用户 ID](https://support.discord.com/hc/en-us/articles/206346498-Where-can-I-find-my-User-Server-Message-ID)。保存设置。如果提示需要重启 Gateway，请参阅[重启 Hermes Gateway](#重启-hermes-gateway)。
4. 给机器人发私信。如果收到配对码，运行 `hermes pairing list` 核对发送人。将 `hermes pairing approve discord CODE` 中的 `CODE` 换成你收到的配对码。再发一条消息，确认机器人能回复。

## 管理技能和插件

- 运行 `hermes skills list` 查看已有技能。在 `hermes skills search` 后加关键词搜索，在 `hermes skills inspect` 后加技能标识查看内容。确认可信后，再用 `hermes skills install` 加同一标识安装。
- 全新安装默认关闭 Google Gemini、Hermes Mobile、QQ Bot 和微信插件。以 QQ Bot 为例，运行 `hermes plugins install qqbot --enable` 安装并启用，再用 `hermes plugins list` 查看状态。账号需要另外配置。不用的插件可以保持关闭。
- 运行 `hermes config path` 查找生效的配置文件，用 `hermes config check` 检查配置。先备份档案，再用 `hermes config edit` 编辑。终端执行环境请保留 SSH。

## 核对旧版集成的兼容性

- **局域网电脑**。默认 SSH 连接让工具在应用沙盒中运行，不能直接登录另一台电脑。[局域网教程](hermes-ssh.md)介绍的是另一条 SSH 连接，沿用前请核对路径和权限。

## 重启 Hermes Gateway

如果修改配置后提示需要重启 Gateway，请先等正在运行的任务完成。进入聊天页，展开右侧栏，点击 **+**，选择 **Terminal**。

重启 Gateway 会断开网页终端连接，SSH 沙盒会继续运行。请先保存工作。如果想保留终端会话，请在开始工作前先进入 tmux。

### 用 tmux 保留终端会话

Hermes Agent 已预装 tmux。执行以下命令，创建名为 `work` 的会话。如果会话已存在，会直接进入该会话。

```bash
tmux new -As work
```

在这个会话中运行需要保留的命令。进入 tmux 之前已经启动的任务不会自动转入会话。

### 重启并恢复会话

在 **Terminal** 中执行以下命令。如果无需保留终端会话，可以跳过 tmux 步骤，直接执行这条命令。

```bash
hermes gateway restart
```

等聊天恢复连接后，重新打开 **Terminal**。如果之前创建了 `work` 会话，执行以下命令回到原会话。

```bash
tmux attach -t work
```

此时应能看到之前的终端环境。如果提示找不到会话，执行 `tmux ls` 核对会话名称。重启或升级整个应用可能会替换容器，导致 tmux 会话结束。操作前请另行保存工作。

## 让助手使用 Olares（可选）

打开对话，展开右侧栏并点击 **Terminal**。应用已预装 Olares CLI 和 12 个 Olares Skills。先检查版本和技能列表。

```bash
olares-cli version
olares-cli skills list
```

普通聊天无需登录 CLI。若希望助手操作 Olares，请使用权限受限的专用账号，将下面的 `USER@DOMAIN` 换成该账号的 Olares ID。只在终端按提示输入密码和验证码。

```bash
olares-cli profile login --olares-id USER@DOMAIN
olares-cli profile whoami
```

确认显示的是预期账号。网页终端中的 Olares CLI 和助手共用本应用的 SSH 沙盒登录状态，重启后仍保留。电脑和其他应用的登录不会自动带入。沙盒内的脚本也能使用该账号。请勿运行不可信代码。要移除授权，运行 `olares-cli profile list`，再将 `olares-cli profile remove NAME` 中的 `NAME` 替换成对应的配置名并执行。

## 连接 Open WebUI 或 Hermes Workspace（可选）

Gateway API 默认关闭。持有密钥且能访问入口的客户端可调用助手及其工具，包括已登录的 Olares CLI。仅向可信客户端提供密钥。

1. 在**设置** > **应用** > **Hermes Agent 2** 中，用密码管理器生成 64 位随机十六进制字符串，填入 `GATEWAY_CHAT_KEY`。旧版密钥不会自动生效。
2. 将 `API_SERVER_ENABLED` 设为 `true`，保存并等应用就绪。复制 **Hermes Gateway API** 的内部入口地址。
3. 选择客户端并配置连接。
   - **Open WebUI**。添加 OpenAI 兼容连接，在入口地址末尾加上 `/v1`，将新密钥填入 API Key，选择 `hermes-agent`。
   - **Hermes Workspace**。将入口原地址填入 `HERMES_GATEWAY_URL`，不加 `/v1`。将密钥填入 `HERMES_API_TOKEN`，留空 Dashboard 地址。该连接只提供聊天，不同步 Dashboard 会话、任务和配置。
4. 发送一道简单算术题。若返回 401，请核对密钥和大小写。若返回 404，请核对开关、密钥格式和地址。停用时将开关改为 `false` 并保存。

## 从旧应用迁移数据（可选）

先安装并打开 **Hermes Agent 2**。仅支持从原版主实例 `hermesagent` 迁移至 `hermesagent2`，不支持克隆。迁移工具按 AppID 和原版聊天数据库识别来源，不限制来源的 Chart 版本。正式市场的 1.3.54 和测试市场恢复原版后的 2.0.3 都可以使用。

如果提示找不到聊天数据库，请检查原版实例、数据目录和文件访问权限。没有历史记录时可直接使用新版，无需迁移。请勿创建空数据库或手动覆盖文件。

先备份文件管理器中的 `Data/hermesagent/`、`Data/hermesagent2/` 和应用设置。迁移会停止两个应用，用旧版的部分数据替换新版当前档案，并保留一份可回退的副本。两个应用的聊天记录不会合并。

请保留两个应用。迁移要求旧版已有聊天数据库 `Data/hermesagent/home/state.db`，快照解压后不超过 1 GiB，条目不超过 20,000。请预留额外空间用于临时副本。没有历史记录时可直接使用新版。快照可能包含密钥，请勿分享。不要同时从两个入口执行迁移。

### 用 Lares 迁移

无需安装迁移技能。请使用有权管理两个应用并访问其文件的账号。迁移不会自动为两个应用创建独立备份，临时压缩包也不能用作备份。

> 请把旧版 Hermes Agent 的数据迁移到 Hermes Agent 2。请先用选项卡列出已安装的 Hermes Agent 应用，让我选择来源和目标。按目标应用的商店迁移说明预览，等我另发消息确认。

1. 核对来源 `hermesagent` 和目标 `hermesagent2`。选项可能包含其他实例。若名称不清楚或目标缺失，先停下来核对应用市场，不要猜选。
2. Lares 应读取 `Data/hermesagent2/migration/README.md` 中的英文说明，并对照应用市场的 SHA-256 校验脚本。若它建议直接复制文件或改用其他工具，请停止操作。
3. 确认预览中的两个应用、停机影响、档案替换和凭据转移。选中应用不会授权迁移。完成备份后，在同一会话中于 10 分钟内单独回复“开始迁移”。超时或状态变化后，重新预览。

### 在电脑上用 Olares CLI 迁移

也可以下载并解压[迁移工具](/skills/olares-agent-migration.zip)。用有权管理两个应用和读写其数据的账号登录 Olares CLI。在解压后的 `scripts` 目录用 Python 3 运行以下命令。Windows 可将 `python3` 换成 `python`。

```bash
python3 migrate.py hermes status
python3 migrate.py hermes migrate
```

请在交互式终端中核对来源和目标。迁移时输入 `MIGRATE hermesagent2`，回退时输入 `ROLLBACK hermesagent2`。直接按回车取消。不要通过管道或命令行参数代替确认。

### 检查迁移结果

兼容的模型配置、API Key 和应用内保存的有效登录信息可以迁移。授权过期或仅保存在外部 CLI 中时，请重新登录。Hermes 还会读取旧应用设置中的 Telegram 和 Discord 白名单。使用第三方账号前，请先核对设置。

Slack 使用内置插件。飞书配置兼容且允许自动安装时，迁移工具会联网安装官方飞书插件。请核对原来的启用状态和白名单。插件不可用或权限冲突时，请先复核保留的配置再启用渠道。WhatsApp 需要重新配对。

**为什么旧版没有自动启动？** 新版导入成功后会自动启动。旧版数据仍保留，旧版保持停止，避免两个版本同时接收消息、重复回复或重复执行定时任务。要切回旧版，先停止新版，再启动旧版。新版中的后续改动不会同步回去。

看到 `IMPORTED` 后，检查 `Data/hermesagent2/migration/result.json`、历史对话、工作区和自定义技能。部分凭据、渠道、任务和技能可能需要重新配置。兼容的任务和渠道可能立即恢复。旧版的软件安装和容器环境不会复制。

### 迁移没有完成怎么办？

先保留两个应用及迁移文件，在应用市场查看运行状态。请 Lares 检查迁移状态，或运行 `python3 migrate.py hermes status`。

- **预检查失败**时，本次操作尚未停机。核对账号、应用来源、版本、脚本校验值和聊天数据库。没有历史记录时可以直接使用新版。
- **停机后中断**时，两边可能都没有运行。检查网络、存储空间和应用状态。确认上一次命令已经结束，排除临时故障后再重试同一操作。不要并行迁移，也不要手工删除请求和快照。重复导入不会覆盖迁移后新增的数据。
- **出现 `REJECTED` 或回执不一致**时，停止重试。保留现场，联系支持人员，仅提供失败阶段和状态。不要发送压缩包、密钥或完整日志。

### 恢复新版迁移前的档案

可让 Lares 按目标应用的商店说明预览数据回退，核对后另发“开始回退”。回退不会启动旧版。

要恢复新版迁移前的档案，先备份新改动，运行 `python3 migrate.py hermes rollback`。确认 `ROLLED_BACK` 后，导入后的档案保存在 `Data/hermesagent2/agent/rolled-back/`。回退后工具会阻止再次导入。

## 控制文件访问

在 Olares 设置中打开**应用**，选择 **Hermes Agent 2**，进入**管理环境变量**。仅在确有需要时开启 `ALLOW_HOME_DIR_ACCESS` 或 `ALLOW_EXTERNAL_DIR_ACCESS` 并应用更改。普通聊天无需开启。

## 助手没有回复怎么办？

- 回到 **Router** 的 **Default models** 页面。如果 `default-chat` 不可用，等待模型启动，或选择已运行的模型。看到 **Callable** 后重新发送消息。
- 找不到 **Terminal** 时，请先进入聊天页并展开右侧栏。如果终端连接失败，确认已登录 Olares，再从启动台重新打开 **Hermes Agent 2**。
