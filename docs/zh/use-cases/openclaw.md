---
outline: [2, 3]
description: 在 Olares 上使用 OpenClaw 对话，设置助手偏好、消息渠道、搜索和技能。
head:
  - - meta
    - name: keywords
      content: "Olares, OpenClaw, Router, default-chat, SSH 沙盒, 网页终端"
app_version: "1.0.0"
doc_version: "5.0"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/openclaw.md)为准。
:::

# OpenClaw 2 使用指南

用 OpenClaw 准备聚会采购清单时，人数变了，你只要告诉它新增几位客人，就能重新计算采购量。全新安装的 Chart 1.0.0 会自动使用 Router 中的默认聊天模型。通过 Olares 网页首次聊天，可以跳过[旧版教程](openclaw-1x.md)里的初始化向导、复制 Gateway Token 和设备配对步骤。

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

1. 在应用市场搜索 **OpenClaw 2**，在详情页查看 **Chart version**。下文以全新安装 Chart 1.0.0 为例。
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

先安装并打开 **OpenClaw 2**。只支持主实例 `clawdbot` 1.x → `openclaw`，不支持克隆。先备份文件管理器中的 `Data/clawdbot/`、`Data/openclaw/` 和应用设置。迁移会停止两个应用，用旧版的部分数据替换新版当前档案，并保留一份可回退的副本。两个应用的聊天记录不会合并。旧版保持停止，避免重复执行定时任务。

请保留两个应用。迁移要求旧版已有聊天数据库 `Data/clawdbot/config/agents/main/agent/openclaw-agent.sqlite`，快照解压后不超过 1 GiB，条目不超过 20,000。请预留额外空间用于临时副本。没有历史记录时可直接使用新版。快照可能包含密钥，请勿分享。不要同时从两个入口执行迁移。

### 用 Lares 迁移

无需提前安装迁移技能。使用有权管理两个应用和读写其文件的账号登录。备份完成后，向 Lares 发送以下消息。

> 我已备份，同意停机、替换新版档案并导入模型密钥与渠道设置，请按应用市场 openclaw 的迁移说明把 clawdbot 迁移到 openclaw。

Lares 默认读取英文说明 `Data/openclaw/migration/README.md`。Lares 会根据应用市场公布的 SHA-256 校验脚本。如果校验失败，请停止操作，核对安装版本和市场来源。

### 在电脑上用 Olares CLI 迁移

也可以下载并解压[迁移工具](/skills/olares-agent-migration.zip)。用有权管理两个应用和读写其数据的账号登录 Olares CLI。在解压后的 `scripts` 目录用 Python 3 运行以下命令。Windows 可将 `python3` 换成 `python`。

```bash
python3 migrate.py openclaw status
python3 migrate.py openclaw migrate --confirm
```

### 检查结果或回退

兼容的模型配置、API Key 和应用内保存的有效登录信息可以迁移。授权过期或仅保存在外部 CLI 中时，请重新登录。使用第三方账号前，请先核对设置。

配置兼容时，迁移工具会按需安装缺少的 Slack 或飞书插件，下载需要联网。请核对原来的启用状态和白名单。插件不可用或权限冲突时，请先复核保留的配置再启用渠道。WhatsApp 需要重新配对。

迁移或回退期间，如果 Olares 提示有其他操作正在进行，导致应用无法恢复启动，工具会等待 25 秒。确认同一应用仍有相同冲突后，工具会重试一次。遇到其他错误，请先检查应用状态。使用 Lares 时，可以要求它继续或回退从 `clawdbot` 到 `openclaw` 的迁移。

看到 `IMPORTED` 后，检查 `Data/openclaw/migration/result.json`、历史对话、工作区和自定义技能。部分凭据、渠道、任务和技能可能需要重新配置。兼容的任务和渠道可能立即恢复。旧版的软件安装和容器环境不会复制。

网络中断后，先查状态。确认没有迁移正在运行后，用相同命令重试。已完成的导入不会覆盖新改动。若报告为 `REJECTED`，保留数据并联系维护者。

要恢复新版迁移前的档案，先备份新改动，运行 `python3 migrate.py openclaw rollback --confirm`。确认 `ROLLED_BACK` 后，导入后的档案保存在 `Data/openclaw/agent/rolled-back/`。回退后工具会阻止再次导入。若想继续使用旧版，先停止新版，再启动旧版。新改动不会同步回旧版。

## 控制文件访问

在 Olares 设置中打开**应用**，选择 **OpenClaw 2**，进入**管理环境变量**。仅在确有需要时开启 `ALLOW_HOME_DIR_ACCESS` 或 `ALLOW_EXTERNAL_DIR_ACCESS` 并应用更改。普通聊天无需开启。

## 助手没有回复怎么办？

- 回到 **Router** 的 **Default models** 页面。如果 `default-chat` 不可用，等待模型启动，或选择已运行的模型。看到 **Callable** 后重新发送消息。
- 如果页面要求输入令牌，请核对 Chart 版本，确认已登录 Olares，再从启动台重新打开 **OpenClaw 2**。不要把令牌粘贴到聊天框。
