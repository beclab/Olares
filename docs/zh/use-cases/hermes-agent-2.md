---
outline: [2, 3]
title: Hermes Agent（新版）
description: 在 Olares 上使用 Hermes Agent 对话，配置 Discord、委派任务、管理技能和插件。
head:
  - - meta
    - name: keywords
      content: "Olares, Hermes Agent, Router, default-chat, SSH 沙盒, 网页终端"
app_version: "3.0.1"
doc_version: "1.0"
doc_updated: "2026-12-31"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/hermes-agent-2.md)为准。
:::

# Hermes Agent（新版）使用指南

用 Hermes Agent 规划聚会采购时，你可以在同一段对话里补充人数变化，让助手更新采购清单。全新安装的 Chart 3.0.1 会自动使用 Router 中的默认聊天模型。打开网页就能聊天，无需运行 `hermes setup` 或手填 API 密钥。[旧版教程](hermes-legacy.md)中的多个快捷方式已经合并为一个入口。

:::tip 为什么要单独安装新版？
由于上游项目持续迭代，新版本在运行架构、配置方式、沙盒机制及插件管理等方面发生了较大变化，与旧版本存在一定的兼容性差异。直接升级可能导致部分已有配置失效、历史数据无法正常加载，甚至影响现有服务的运行。

为降低升级风险，保障现有用户的数据安全和使用连续性，Olares 采用独立应用的方式发布 **Hermes Agent**（`hermesagent2`）。新旧版本可以同时安装，数据相互独立。你可以先体验新版，再通过 Lares 迁移旧版（`hermesagent`）的部分数据，并根据实际使用情况决定是否继续使用旧版。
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

### 使用云端模型

使用管理员账号，在 [Router](olares-router.md) 中打开 **LLM** > **Manage providers**，选择服务商并填写 API 密钥。记下 **Default models** 中的原选项，再为 `default-chat` 选择云端模型。所有使用该默认模型的应用都会受影响，需要时可切回原选项。迁移后，如果档案中直接指定了模型服务商，应用可能仍会使用该服务商。

## 安装并打开 Hermes Agent

新版在市场中显示为 **Hermes Agent**（`hermesagent2`），早期名称为 **Hermes Agent 2**。旧版可能显示为 **Hermes Agent (Legacy)** 或 **Hermes Agent**（`hermesagent`）。如果两者同名，请以应用 ID 为准。

1. 在应用市场搜索 **Hermes Agent**，在详情页查看 **Chart version**。下文以全新安装 Chart 3.0.1 为例。
2. 点击**获取**，然后点击**安装**。等待启动台出现 Hermes Agent。
3. 打开 **Hermes Agent**，开始新对话。网页终端也在这个入口里。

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

1. 在**设置** > **应用** > **Hermes Agent** 中，用密码管理器生成 64 位随机十六进制字符串，填入 `GATEWAY_CHAT_KEY`。旧版密钥不会自动生效。
2. 将 `API_SERVER_ENABLED` 设为 `true`，保存并等应用就绪。复制 **Hermes Gateway API** 的内部入口地址。
3. 选择客户端并配置连接。
   - **Open WebUI**。添加 OpenAI 兼容连接，在入口地址末尾加上 `/v1`，将新密钥填入 API Key，选择 `hermes-agent`。
   - **Hermes Workspace**。将入口原地址填入 `HERMES_GATEWAY_URL`，不加 `/v1`。将密钥填入 `HERMES_API_TOKEN`，留空 Dashboard 地址。该连接只提供聊天，不同步 Dashboard 会话、任务和配置。
4. 发送一道简单算术题。若返回 401，请核对密钥和大小写。若返回 404，请核对开关、密钥格式和地址。停用时将开关改为 `false` 并保存。

## 从旧应用迁移数据（可选）

先安装并打开 **Hermes Agent**。仅支持原始实例 `hermesagent` → `hermesagent2`，不支持克隆实例。工具会核对旧版应用 ID 和数据库目录结构。只要来源受支持，两个应用可以来自不同市场。没有旧聊天记录时可跳过迁移。

:::warning
迁移会停止两个应用，**替换 Hermes Agent 当前使用的档案**，不会合并聊天记录。旧版数据保留在原处。只导入可信数据。兼容的渠道和定时任务可能立即恢复运行，需要先审核的请在备份前停用。
:::

| 数据 | 迁移后需要核对的内容 |
| --- | --- |
| 对话和文件 | 检查聊天记录、工作区文件、记忆和兼容的自定义技能。检查有冲突的项目和需要额外权限的任务。 |
| 模型 | 兼容的服务商配置、API 密钥和应用管理的有效登录状态可以迁移。会话已过期或仅在外部 CLI 中登录时，需重新登录。 |
| 渠道 | 核对 Telegram、Discord、Slack 和飞书的凭据、允许名单和启用状态。兼容的设置会保留。WhatsApp 需重新配对。 |
| 工具 | 按需重新安装 Homebrew、pip 和 npm 软件包。 |

Hermes 还会读取旧版的渠道设置，请确保账号有相应权限。在**设置** > **应用** > **Hermes Agent** > **管理环境变量**中，先核对全局允许名单 `GATEWAY_ALLOWED_USERS`，再检查 `TELEGRAM_ALLOWED_USERS` 和 `DISCORD_ALLOWED_USERS`。多个用户 ID 用英文逗号分隔。这里显示的是应用设置中的覆盖值。字段留空时，迁移的名单仍可能生效。请查看迁移报告，并用允许和未授权的账号分别测试，确认权限符合预期。

如果密钥有冲突，优先使用 Olares 集成管理的 `OPENAI_API_KEY` 和 `ANTHROPIC_API_KEY`，请核对旧版 `.env` 中的值是否仍适用。API 客户端需改用新版 Gateway API 密钥。Slack 插件已内置。若已启用飞书且允许自动安装，迁移时需联网下载官方插件。

### 备份两个应用

1. 使用能管理两个应用并读取其文件的账号，妥善保存两边的应用设置。等任务结束后，在应用市场停止两个应用，确认都显示**已停止**。
2. 打开**文件**，将 `Data/hermesagent/` 和 `Data/hermesagent2/` 两个完整目录连同隐藏文件分别**复制**到两个应用目录以外、按日期命名的私密备份目录。保留原文件。备份可能包含密钥，请勿分享。
3. 确认没有跳过文件。在备份中检查 `hermesagent/home/state.db` 的大小大于零，再从 `hermesagent2/` 读取一个已知文件。如果权限不足或复制不完整，先联系管理员处理。不要创建空数据库。
4. **预留迁移空间。** 从 Chart 3.0.1 起，旧版 `Data/hermesagent/home/` 生成的 ZIP 压缩包不能超过 5 GiB。导入时会跳过依赖缓存，筛选后最多导入 100,000 个文件，解压后合计不超过 5 GiB。缓存仍可能占用压缩包空间。解压和保留回退副本还需要额外空间。请保留自己的备份。

如果备份后决定取消迁移，且尚未确认执行，请在市场中手动启动旧版，保持新版停止。

### 通过 Lares 迁移

每次迁移只选一种方式。使用 Lares 无需额外安装技能。新旧应用在市场中可能同名，请使用应用 ID 区分。在 Lares 新建对话，选择支持工具调用的模型，发送下面这句话。

> 按 Olares 文件中的说明，预览从 hermesagent 到 hermesagent2 的数据迁移。

如果 Lares 找不到迁移说明，请告诉它文件路径 `drive/Data/hermesagent2/migration/README.md`。

1. 如果 Lares 提示你选择应用，来源选 `hermesagent`，目标选 `hermesagent2`。这一步只确定迁移方向。
2. 生成预览前，Lares 应对照目标应用的市场说明校验脚本的 SHA-256。如果校验失败或 Lares 建议直接复制文件，请停止操作。
3. 预览不会停止应用或改写档案。在确认卡片上核对迁移方向是否为 `hermesagent` → `hermesagent2`，并阅读停机、凭据转移和档案替换提示。如果方向有误或不明确，或者你只想预览，请选择**取消**（Cancel）并提交，等 Lares 确认计划已取消。
4. 如果决定迁移，请先确认两个应用都已备份，再于预览生成后 10 分钟内选择**确认迁移**（Confirm migration）并提交。

Lares 负责处理你的选择。迁移工具检查计划，不读取聊天记录，也无法独立验证点击。每份计划只能执行一次。用同一账号为这两个应用重新生成预览后，上一份计划即失效。

如果卡片没有出现、已关闭或已过期，请先检查迁移状态，不要用文字回复代替卡片确认。如果迁移尚未开始，可以在新对话中重发提示词，并请 Lares 在预览后调用 `ask_user_question` 显示卡片。也可以改用下方交互式命令。如果应用状态发生变化或迁移意外中断，请先检查状态，再重新预览。

### 在电脑上通过 Olares CLI 迁移

在电脑上[安装并登录 Olares CLI](../developer/cli-install.md)，运行 `olares-cli profile whoami` 核对账号。下载并解压[迁移工具](/skills/olares-agent-migration.zip)，在 `olares-agent-migration/scripts` 目录打开交互式终端。确认 `hermes_transfer.py` 的 SHA-256 与应用市场 Hermes Agent 详情页的 `MIGRATION_SHA256` 一致。如果显示脚本校验失败，请核对已安装版本，并按该版本应用市场页面的说明获取匹配脚本。不要跳过校验。请使用 Python 3。Windows 上可将 `python3` 换成 `python`。

```bash
python3 migrate.py hermes status
python3 migrate.py hermes migrate
```

核对预览后，在 10 分钟内输入 `MIGRATE hermesagent2`。直接按回车可取消。工具不接受管道输入或免确认参数。校验失败时请停止操作。

### 验证迁移结果

若其他 Olares 操作占用锁，工具会自动重试一次。请等当前操作结束后再尝试。

等待迁移命令成功结束。查询状态时应看到 `IMPORTED` 和 `pending: False`，新版应已启动。若仍是 `pending: True`，请先等原命令结束。若命令已中断，请按下方步骤处理。旧版保持停止，避免重复回复消息或执行定时任务。打开 `Data/hermesagent2/migration/result.json`，核对 `history`，查看 `review` 中列出的原因和处理建议。打开一条熟悉的旧对话，发送一条无敏感信息的测试消息，并核对模型、文件、技能、渠道权限和定时任务。

### 迁移没有完成怎么办？

先保留两个应用及迁移文件，在应用市场查看运行状态。请 Lares 检查迁移状态，或运行 `python3 migrate.py hermes status`。

- **预检查失败**时，本次操作尚未停机。核对账号、应用来源、版本、脚本校验值和聊天数据库。没有历史记录时可以直接使用新版。
- **迁移中断或超时**。新版可能仍在导入。保留两个应用和迁移文件，检查网络、可用空间和应用状态。不要同时启动第二次迁移。如果状态为 `IMPORTED` 且 `pending: False`，直接检查迁移结果。等上一次命令结束且新版启动完成后，如果仍显示 `IMPORTED` 和 `pending: True`，可再次执行同一迁移命令，核对回执并完成清理。数据不会重复导入。
- **迁移被拒绝（`REJECTED`）**。先查看 `Data/hermesagent2/migration/result.json`。如果新版校验失败，应用会尝试恢复迁移前的新版数据。若看到 `previousFailure: native`，请先检查 `failedReason`。恢复原数据不代表迁移成功。
- **重新发起迁移**。如果上次导入在切换数据前被拒绝，请先解决报错提示的问题，升级新版应用或重启新版一次，再查询状态。系统不会自动重试。只有显示 `FRESH` 且 `pending: False` 时，才重新备份两个应用，通过 Lares 或原有 CLI 重新发起并确认迁移。
- **仍然被拒绝或回执不匹配（`Receipt mismatch`）**。停止重试，保留所有迁移文件。联系技术支持时只提供失败阶段和状态，不要发送压缩包、密钥或完整日志。

### 切回旧版或撤销迁移

**只想继续用旧版**时，先备份最近的改动，停止 **Hermes Agent**，再启动旧版即可，无需回退。两个应用后续的改动不会互相同步。

**想恢复 Hermes Agent 迁移前的档案**时，先备份新版当前数据，保持旧版停止。任选一种方式撤销迁移。

- 使用 Lares 时，发送下方消息。先核对卡片中的目标应用和回退影响，再于 10 分钟内选择**确认回退**（Confirm rollback）并提交。要保留当前档案，选择**取消**（Cancel）。
- 使用 CLI 时，运行 `python3 migrate.py hermes rollback`，核对预览后输入 `ROLLBACK hermesagent2`。

> 帮我把 Hermes Agent（hermesagent2）回退到迁移前的状态。按目标应用的市场说明预览回退，请显示原生单选确认卡片，等我选择。

回退仅恢复新版的 Agent 档案。沙盒里安装的软件、Olares CLI 登录状态和应用设置不会随之还原。命令成功结束并显示 `ROLLED_BACK` 后，请确认新版已启动，旧版仍保持停止。导入后的档案保存在 `Data/hermesagent2/agent/rolled-back/`。请保留该目录。为保护这份归档，工具会阻止再次导入。

## 控制文件访问

在 Olares 设置中打开**应用**，选择 **Hermes Agent**，进入**管理环境变量**。仅在确有需要时开启 `ALLOW_HOME_DIR_ACCESS` 或 `ALLOW_EXTERNAL_DIR_ACCESS` 并应用更改。普通聊天无需开启。

这两项权限分别允许 SSH 沙盒读写 `/home/userdata/home/` 和 `/home/userdata/external/`。请按需授权。

### 与沙盒交换文件

只需处理单个文件时，打开**沙盒附件**，点击**上传到沙盒**，选择不含敏感信息且不超过 8 MiB 的 CSV 文件。点击**复制路径**，将路径粘贴到聊天中，让助手汇总文件内容并保存到 `/home/sandbox/workspace/exchange/result.csv`。在面板中输入 `result.csv`，点击**下载文件**。不同对话共用这个交换目录。

要检查 Homebrew，可让助手在 SSH 沙盒中运行 `brew --version`。网页终端使用独立的运行环境。通过 Homebrew、pip、uv 或 npm 安装依赖时，只选择可信的软件包。

## 助手没有回复怎么办？

- 回到 **Router** 的 **Default models** 页面。如果 `default-chat` 不可用，等待模型启动，或选择已运行的模型。看到 **Callable** 后重新发送消息。
- 找不到 **Terminal** 时，请先进入聊天页并展开右侧栏。如果终端连接失败，确认已登录 Olares，再从启动台重新打开 **Hermes Agent**。
- 如果聊天正常，但终端返回 `503`，请重新登录。若问题仍在，请管理员检查应用入口服务能否解析应用域名并通过 HTTPS 访问。不要公开终端端口。
