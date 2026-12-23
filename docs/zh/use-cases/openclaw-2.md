---
outline: [2, 3]
title: OpenClaw 2
description: 在 Olares 上使用 OpenClaw 2 对话，设置助手偏好、消息渠道、搜索和技能。
head:
  - - meta
    - name: keywords
      content: "Olares, OpenClaw 2, Router, default-chat, SSH 沙盒, 网页终端"
app_version: "1.0.1"
doc_version: "5.0"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/openclaw-2.md)为准。
:::

# OpenClaw 2 使用指南

用 OpenClaw 准备聚会采购清单时，人数变了，你只要告诉它新增几位客人，就能重新计算采购量。全新安装的 Chart 1.0.1 会自动使用 Router 中的默认聊天模型。通过 Olares 网页首次聊天，可以跳过[旧版教程](openclaw.md)里的初始化向导、复制 Gateway Token 和设备配对步骤。

:::tip
本文适用于 **OpenClaw 2**（`openclaw`）。安装后旧应用 `clawdbot` 仍然保留。需要带入旧数据时，请按下文主动迁移。
:::

## 学习目标

- 在 Router 中选择聊天模型并开始对话。
- 在同一段对话中补充信息，让助手更新结果。
- 找到网页终端，查看模型和命令执行设置。
- 设置助手偏好，按需连接消息渠道和搜索服务。

## 准备聊天模型

请使用 Olares 1.12.8 或更高版本，并准备一个 Router 可用的聊天模型。使用本地模型时，先安装[模型应用](llm-base-apps.md)，等待模型加载完成。

1. 从启动台打开 **Router**，进入 **Default models**。
2. 为 `default-chat` 选择已启动的模型，等待状态变为 **Callable**。如果当前模型已经可用，保留原选择即可。

建议选择支持工具调用的模型。

## 安装并打开 OpenClaw

1. 在应用市场搜索 **OpenClaw 2**，在详情页查看 **Chart version**。下文以全新安装 Chart 1.0.1 为例。
2. 点击**获取**，然后点击**安装**。等待启动台出现 OpenClaw。
3. 打开 **OpenClaw 2**，进入 **Chat**。需要查看或修改配置时，再打开 **OpenClaw CLI (SSH)**。

:::warning
请只打开可信文件、执行可信代码。SSH 沙盒中的代码可以在 OpenClaw 中代你执行操作。应用不会阻止沙盒连接内网服务。网页终端还可以读取凭据和修改配置。
:::

## 更新采购清单

在聊天框中发送下面的问题。

> 周六有 12 位客人，每位需要 2 瓶水。现有 8 瓶，还要买几瓶？

还需要买 16 瓶。留在这段对话里，接着问。

> 又来 3 位客人，其他条件不变。现在还要买几瓶？

现在还需要买 22 瓶。如果助手反过来询问原来的人数或库存，请确认两条消息发在同一段对话里。

## 查看当前设置

从启动台打开 **OpenClaw CLI (SSH)**，逐条运行以下命令。

```bash
openclaw config get agents.defaults.model.primary
openclaw config get agents.defaults.sandbox.backend
openclaw config validate
```

前两条命令应分别显示 `olares/default-chat` 和 `ssh`。最后一条检查配置文件是否有效。只有打算重新配置时，才需要考虑运行 `openclaw onboard --classic`。

## 设置称呼和回复偏好

在 **Chat** 里告诉 OpenClaw 你希望它记住什么。例如：

> 请叫我小林。以后列采购清单时用简短的项目符号。把这两条偏好写到 USER.md，并告诉我改了什么。

打开 **OpenClaw CLI (SSH)**，运行 `cd ~/.openclaw/live/workspace && ls -l USER.md IDENTITY.md SOUL.md`，再用 `cat USER.md` 查看内容。个人偏好写在 `USER.md`，助手的名字写在 `IDENTITY.md`，语气和行为边界写在 `SOUL.md`。如果没有保存，请明确指定要更新的文件。新建一段对话，看看助手是否沿用了这些偏好。

## 按需配置其他功能

以下操作都在 **OpenClaw CLI (SSH)** 中完成。每次只配置需要的部分，无需重跑初始化向导。

### 连接消息渠道

1. 在消息平台创建机器人。以 Discord 为例，在 [Discord 开发者门户](https://discord.com/developers/applications)创建应用，配置机器人并邀请它进入私人测试服务器。只授予目标频道所需的权限。
2. 运行 `openclaw configure --section channels`，选择消息平台，在终端中填写凭据。启用前将访问范围限制在自己的账号或私人频道。
3. 运行 `openclaw channels status --probe`。用允许的账号发送消息。如果平台要求配对，先核对发送人。登录 Olares 不会自动授权外部聊天账号。

### 启用搜索并检查技能

- **网页搜索**。运行 `openclaw configure --section web`，选择搜索服务，按提示填写凭据。让助手查找一条近期信息并附上来源链接。能正常聊天并不代表已启用搜索。
- **技能**。运行 `openclaw skills list` 和 `openclaw skills check`。将 `openclaw skills info NAME` 中的 `NAME` 换成列表中的技能名称，查看缺少哪些依赖。安装可信技能前，先运行 `openclaw skills install --help` 查看用法。
- **插件**。运行 `openclaw plugins list` 查看列表，用 `openclaw configure --section plugins` 调整启用的插件。CLI 和 SSH 沙盒的文件系统彼此独立，请在工具实际运行的环境里安装依赖。

### 检查模型和设备连接

长任务建议使用支持工具调用、上下文至少为 64K 的模型。在 **Router** 的 **LLM** 页面打开模型卡片，查看实际上下文上限。请求超限时，缩短对话或换用容量更大的模型。修改 Router 的默认模型也可能影响其他应用。

Olares 网页入口通过受信任代理认证。手机客户端可能需要另一种连接方式。[旧版移动端教程](openclaw-mobile.md)介绍的是单独的配对流程。不要为了照搬旧步骤而修改 Gateway 认证或开放端口。

## 重启 OpenClaw Gateway

如果修改配置后提示需要重启 Gateway，请先等正在运行的任务完成。从启动台打开 **OpenClaw CLI (SSH)**，执行以下命令。

```bash
openclaw gateway restart
```

终端和 SSH 沙盒会继续运行，聊天连接可能短暂中断。重新连接后，发送一条简短消息，确认 OpenClaw 能正常回复。

## 让助手使用 Olares（可选）

从启动台打开 **OpenClaw CLI (SSH)**。应用已预装 Olares CLI 和 12 个 Olares Skills。先检查版本和技能列表。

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

## 从旧应用迁移数据（可选）

先安装并打开 **OpenClaw 2**。仅支持从原版主实例 `clawdbot` 迁移至 `openclaw`，不支持克隆。迁移工具按 AppID 和原版聊天数据库识别来源，不限制来源的 Chart 版本。正式市场的 1.0.58 和测试市场恢复原版后的 2.0.2 都可以使用。

如果提示找不到聊天数据库，请检查原版实例、数据目录和文件访问权限。没有历史记录时可直接使用新版，无需迁移。请勿创建空数据库或手动覆盖文件。

先备份文件管理器中的 `Data/clawdbot/`、`Data/openclaw/` 和应用设置。迁移会停止两个应用，用旧版的部分数据替换新版当前档案，并保留一份可回退的副本。两个应用的聊天记录不会合并。

请保留两个应用。迁移要求旧版已有聊天数据库 `Data/clawdbot/config/agents/main/agent/openclaw-agent.sqlite`，快照解压后不超过 1 GiB，条目不超过 20,000。请预留额外空间用于临时副本。没有历史记录时可直接使用新版。快照可能包含密钥，请勿分享。不要同时从两个入口执行迁移。

### 用 Lares 迁移

无需安装迁移技能。请使用有权管理两个应用并访问其文件的账号。迁移不会自动为两个应用创建独立备份，临时压缩包也不能用作备份。

> 请把旧版 OpenClaw 的数据迁移到 OpenClaw 2。请先用选项卡列出已安装的 OpenClaw 应用，让我选择来源和目标。按目标应用的商店迁移说明预览，等我另发消息确认。

1. 核对来源 `clawdbot` 和目标 `openclaw`。选项可能包含其他实例。若名称不清楚或目标缺失，先停下来核对应用市场，不要猜选。
2. Lares 应读取 `Data/openclaw/migration/README.md` 中的英文说明，并对照应用市场的 SHA-256 校验脚本。若它建议直接复制文件或改用其他工具，请停止操作。
3. 确认预览中的两个应用、停机影响、档案替换和凭据转移。选中应用不会授权迁移。完成备份后，在同一会话中于 10 分钟内单独回复“开始迁移”。超时或状态变化后，重新预览。

### 在电脑上用 Olares CLI 迁移

也可以下载并解压[迁移工具](/skills/olares-agent-migration.zip)。用有权管理两个应用和读写其数据的账号登录 Olares CLI。在解压后的 `scripts` 目录用 Python 3 运行以下命令。Windows 可将 `python3` 换成 `python`。

```bash
python3 migrate.py openclaw status
python3 migrate.py openclaw migrate
```

请在交互式终端中核对来源和目标。迁移时输入 `MIGRATE openclaw`，回退时输入 `ROLLBACK openclaw`。直接按回车取消。不要通过管道或命令行参数代替确认。

### 检查迁移结果

兼容的模型配置、API Key 和应用内保存的有效登录信息可以迁移。授权过期或仅保存在外部 CLI 中时，请重新登录。使用第三方账号前，请先核对设置。

配置兼容时，迁移工具会按需安装缺少的 Slack 或飞书插件，下载需要联网。请核对原来的启用状态和白名单。插件不可用或权限冲突时，请先复核保留的配置再启用渠道。WhatsApp 需要重新配对。

**为什么旧版没有自动启动？** 新版导入成功后会自动启动。旧版数据仍保留，旧版保持停止，避免两个版本同时接收消息、重复回复或重复执行定时任务。要切回旧版，先停止新版，再启动旧版。新版中的后续改动不会同步回去。

看到 `IMPORTED` 后，检查 `Data/openclaw/migration/result.json`、历史对话、工作区和自定义技能。部分凭据、渠道、任务和技能可能需要重新配置。兼容的任务和渠道可能立即恢复。旧版的软件安装和容器环境不会复制。

### 迁移没有完成怎么办？

先保留两个应用及迁移文件，在应用市场查看运行状态。请 Lares 检查迁移状态，或运行 `python3 migrate.py openclaw status`。

- **预检查失败**时，本次操作尚未停机。核对账号、应用来源、版本、脚本校验值和聊天数据库。没有历史记录时可以直接使用新版。
- **停机后中断**时，两边可能都没有运行。检查网络、存储空间和应用状态。确认上一次命令已经结束，排除临时故障后再重试同一操作。不要并行迁移，也不要手工删除请求和快照。重复导入不会覆盖迁移后新增的数据。
- **出现 `REJECTED` 或回执不一致**时，停止重试。保留现场，联系支持人员，仅提供失败阶段和状态。不要发送压缩包、密钥或完整日志。

### 恢复新版迁移前的档案

可让 Lares 按目标应用的商店说明预览数据回退，核对后另发“开始回退”。回退不会启动旧版。

要恢复新版迁移前的档案，先备份新改动，运行 `python3 migrate.py openclaw rollback`。确认 `ROLLED_BACK` 后，导入后的档案保存在 `Data/openclaw/agent/rolled-back/`。回退后工具会阻止再次导入。

## 控制文件访问

在 Olares 设置中打开**应用**，选择 **OpenClaw 2**，进入**管理环境变量**。仅在确有需要时开启 `ALLOW_HOME_DIR_ACCESS` 或 `ALLOW_EXTERNAL_DIR_ACCESS` 并应用更改。普通聊天无需开启。

## 助手没有回复怎么办？

- 回到 **Router** 的 **Default models** 页面。如果 `default-chat` 不可用，等待模型启动，或选择已运行的模型。看到 **Callable** 后重新发送消息。
- 如果页面要求输入令牌，请核对 Chart 版本，确认已登录 Olares，再从启动台重新打开 **OpenClaw 2**。不要把令牌粘贴到聊天框。
