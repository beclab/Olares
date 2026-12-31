---
outline: [2, 3]
title: OpenClaw（新版）
description: 在 Olares 上使用 OpenClaw 对话，设置助手偏好、消息渠道、搜索和技能。
head:
  - - meta
    - name: keywords
      content: "Olares, OpenClaw, Router, default-chat, SSH 沙盒, 网页终端"
app_version: "3.0.5"
doc_version: "1.1"
doc_updated: "2026-12-31"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/openclaw-2.md)为准。
:::

# OpenClaw（新版）使用指南

用 OpenClaw 准备聚会采购清单时，人数变了，你只要告诉它新增几位客人，就能重新计算采购量。全新安装的 Chart 3.0.5 会自动使用 Router 中的默认聊天模型。通过 Olares 网页首次聊天，可以跳过[旧版教程](openclaw.md)里的初始化向导、复制 Gateway Token 和设备配对步骤。

:::tip 为什么要单独安装新版？
由于上游项目持续迭代，新版本在运行架构、配置方式、沙盒机制及插件管理等方面发生了较大变化，与旧版本存在一定的兼容性差异。直接升级可能导致部分已有配置失效、历史数据无法正常加载，甚至影响现有服务的运行。

为降低升级风险，保障现有用户的数据安全和使用连续性，Olares 采用独立应用的方式发布 **OpenClaw**（`openclaw`）。新旧版本可以同时安装，数据相互独立。你可以先体验新版，再通过 Lares 迁移旧版（`clawdbot`）的部分数据，并根据实际使用情况决定是否继续使用旧版。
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

### 使用云端模型

使用管理员账号，在 [Router](olares-router.md) 中打开 **LLM** > **Manage providers**，选择服务商并填写 API 密钥。记下 **Default models** 中的原选项，再为 `default-chat` 选择云端模型。所有使用该默认模型的应用都会受影响，需要时可切回原选项。迁移后，如果档案中直接指定了模型服务商，应用可能仍会使用该服务商。

## 安装并打开 OpenClaw

新版在市场中显示为 **OpenClaw**（`openclaw`），早期名称为 **OpenClaw 2**。旧版可能显示为 **OpenClaw (Legacy)** 或 **OpenClaw**（`clawdbot`）。如果两者同名，请以应用 ID 为准。

1. 在应用市场搜索 **OpenClaw**，在详情页查看 **Chart version**。下文以全新安装 Chart 3.0.5 为例。
2. 点击**获取**，然后点击**安装**。等待启动台出现 OpenClaw。
3. 打开 **OpenClaw**，进入 **Chat**。需要查看或修改配置时，再打开 **OpenClaw CLI (SSH)**。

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

:::warning 将机器人加入群聊前
同一智能体的私聊和群聊共用工作区。默认情况下，群成员可以让智能体用 `memory_search` 搜索你的笔记，再用 `memory_get` 读取内容，包括 `MEMORY.md` 中的个人记忆。即使禁用这两个工具，智能体仍可能通过 `read` 和 `exec` 读取共享文件。如果不希望群成员看到个人文件，请为群聊使用独立的 OpenClaw 实例。
:::

1. 在消息平台创建机器人。以 Discord 为例，在 [Discord 开发者门户](https://discord.com/developers/applications)创建应用，配置机器人并邀请它进入私人测试服务器。只授予目标频道所需的权限。
2. 运行 `openclaw configure --section channels`，选择消息平台，在终端中填写凭据。启用前将访问范围限制在自己的账号或私人频道。
3. 运行 `openclaw channels status --probe`。用允许的账号发送消息。如果平台要求配对，先核对发送人。登录 Olares 不会自动授权外部聊天账号。

### 配置网页搜索

从 Chart 3.0.2 开始，SSH 沙盒默认允许使用 `web_search`、`web_fetch`、`memory_search` 和 `memory_get`。升级会保留你自定义的沙盒工具权限。如果工具不可用，运行 `openclaw sandbox explain` 查看沙盒权限。

用 `web_search` 搜索网页，用 `web_fetch` 读取指定网址的内容。网页搜索需要先配置搜索服务。以 Olares 上的 SearXNG 为例，按以下步骤操作。

1. 从应用市场安装 SearXNG。前往**设置** > **应用** > **SearXNG** > **入口**，选择 **SearXNG**，复制 **Endpoint** 地址。
2. 在 **OpenClaw CLI (SSH)** 中运行 `openclaw configure --section web`。启用网页搜索，选择 **SearXNG Search**，将地址粘贴到 **SearXNG Base URL**。如果出现安装提示，按提示安装 SearXNG 插件，然后启用网页抓取。
3. 新开一个对话，让 OpenClaw 搜索 Python 官网并抓取 `https://example.com/`。检查回复中是否包含 `python.org` 的链接和网页标题“Example Domain”。

### 追加沙盒工具权限

下面以分析 PDF 文件的 `pdf` 工具为例。要放行其他工具，请把 `pdf` 换成对应的工具 ID。使用同一策略的群聊也会受影响。已有的禁用规则仍然生效，工具仍需兼容的模型。

1. 在 **OpenClaw CLI (SSH)** 中查看当前额外放行的工具，保存输出，方便以后撤销。

   ```bash
   openclaw config get tools.sandbox.tools.alsoAllow --json
   ```

2. 以下命令在默认的四个工具之外追加 `pdf`。它会替换整个列表。第一组是要写入的新列表，第二组必须与当前列表完全一致，包括顺序。如果你的列表与示例不同，请先将两组都换成上一步保存的列表，然后只在第一组末尾添加 `"pdf"`。

   ```bash
   openclaw config set tools.sandbox.tools.alsoAllow \
     '["web_search","web_fetch","memory_search","memory_get","pdf"]' \
     --strict-json \
     --expect-current-json '["web_search","web_fetch","memory_search","memory_get"]'
   ```

   如果原值校验失败，请重新查看当前列表再试。如果第 1 步返回 `Config path is valid but unset`（尚未设置），改用以下命令。它只会在列表不存在时创建列表。

   ```bash
   openclaw config set tools.sandbox.tools.alsoAllow '["pdf"]' --strict-json --expect-current-absent
   ```

3. 运行 `openclaw config validate`。校验通过后，运行 `openclaw sandbox explain`，确认 `allow` 列表中包含 `pdf` 和原先保留的工具。这项改动无需重启 Gateway。

如需撤销，重新读取当前列表，按第 2 步更新配置，只从第一组中移除 `"pdf"`，再按第 3 步检查结果。

### 检查技能和插件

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

先安装并打开 **OpenClaw**。仅支持原始实例 `clawdbot` → `openclaw`，不支持克隆实例。工具会核对旧版应用 ID 和数据库目录结构。只要来源受支持，两个应用可以来自不同市场。没有旧聊天记录时可跳过迁移。

:::warning
迁移会停止两个应用，**替换 OpenClaw 当前使用的档案**，不会合并聊天记录。旧版数据保留在原处。只导入可信数据。兼容的渠道和定时任务可能立即恢复运行，需要先审核的请在备份前停用。
:::

| 数据 | 迁移后需要核对的内容 |
| --- | --- |
| 对话和文件 | 检查聊天记录、工作区文件、记忆和兼容的自定义技能。检查有冲突的项目和需要额外权限的任务。 |
| 模型 | 兼容的服务商配置、API 密钥和应用管理的有效登录状态可以迁移。会话已过期或仅在外部 CLI 中登录时，需重新登录。 |
| 渠道 | 核对 Telegram、Discord、Slack 和飞书的凭据、允许名单和启用状态。兼容的设置会保留。WhatsApp 需重新配对。 |
| 工具 | 按需重新安装 Homebrew、pip 和 npm 软件包。旧版 Docker 环境不会迁移。 |

对于支持的配置，工具会按需联网下载缺少的 Slack 或飞书插件。请确认网络可用，安装后再检查渠道是否已启用。

### 备份两个应用

1. 使用能管理两个应用并读取其文件的账号，妥善保存两边的应用设置。等任务结束后，在应用市场停止两个应用，确认都显示**已停止**。
2. 打开**文件**，将 `Data/clawdbot/` 和 `Data/openclaw/` 两个完整目录连同隐藏文件分别**复制**到两个应用目录以外、按日期命名的私密备份目录。保留原文件。备份可能包含密钥，请勿分享。
3. 确认没有跳过文件。在备份中检查 `clawdbot/config/agents/main/agent/openclaw-agent.sqlite` 的大小大于零，再从 `openclaw/` 读取一个已知文件。如果权限不足或复制不完整，先联系管理员处理。不要创建空数据库。
4. **预留迁移空间。** 从 Chart 3.0.3 起，旧版 `Data/clawdbot/config/` 生成的 ZIP 压缩包不能超过 5 GiB。导入时会跳过依赖缓存，筛选后最多导入 100,000 个文件，解压后合计不超过 5 GiB。缓存仍可能占用压缩包空间。解压和保留回退副本还需要额外空间。请保留自己的备份。

如果备份后决定取消迁移，且尚未确认执行，请在市场中手动启动旧版，保持新版停止。

### 通过 Lares 迁移

每次迁移只选一种方式。使用 Lares 无需额外安装技能。新旧应用在市场中可能同名，请使用应用 ID 区分。在 Lares 新建对话，选择支持工具调用的模型，发送下面这句话。

> 按 Olares 文件中的说明，预览从 clawdbot 到 openclaw 的数据迁移。

如果 Lares 找不到迁移说明，请告诉它文件路径 `drive/Data/openclaw/migration/README.md`。

1. 如果 Lares 提示你选择应用，来源选 `clawdbot`，目标选 `openclaw`。这一步只确定迁移方向。
2. 生成预览前，Lares 应对照目标应用的市场说明校验脚本的 SHA-256。如果校验失败或 Lares 建议直接复制文件，请停止操作。
3. 预览不会停止应用或改写档案。在确认卡片上核对迁移方向是否为 `clawdbot` → `openclaw`，并阅读停机、凭据转移和档案替换提示。如果方向有误或不明确，或者你只想预览，请选择**取消**（Cancel）并提交，等 Lares 确认计划已取消。
4. 如果决定迁移，请先确认两个应用都已备份，再于预览生成后 10 分钟内选择**确认迁移**（Confirm migration）并提交。

Lares 负责处理你的选择。迁移工具检查计划，不读取聊天记录，也无法独立验证点击。每份计划只能执行一次。用同一账号为这两个应用重新生成预览后，上一份计划即失效。

如果卡片没有出现、已关闭或已过期，请先检查迁移状态，不要用文字回复代替卡片确认。如果迁移尚未开始，可以在新对话中重发提示词，并请 Lares 在预览后调用 `ask_user_question` 显示卡片。也可以改用下方交互式命令。如果应用状态发生变化或迁移意外中断，请先检查状态，再重新预览。

### 在电脑上通过 Olares CLI 迁移

在电脑上[安装并登录 Olares CLI](../developer/cli-install.md)，运行 `olares-cli profile whoami` 核对账号。下载并解压[迁移工具](/skills/olares-agent-migration.zip)，在 `olares-agent-migration/scripts` 目录打开交互式终端。如果你使用 Chart 3.0.5，请确认 `openclaw_transfer.py` 的 SHA-256 与应用市场 OpenClaw 详情页的 `MIGRATION_SHA256` 一致。如果显示脚本校验失败，请核对已安装版本，并按该版本应用市场页面的说明获取匹配脚本。不要跳过校验。请使用 Python 3。Windows 上可将 `python3` 换成 `python`。

```bash
python3 migrate.py openclaw status
python3 migrate.py openclaw migrate
```

核对预览后，在 10 分钟内输入 `MIGRATE openclaw`。直接按回车可取消。工具不接受管道输入或免确认参数。校验失败时请停止操作。

### 验证迁移结果

若其他 Olares 操作占用锁，工具会自动重试一次。请等当前操作结束后再尝试。

等待迁移命令成功结束。查询状态时应看到 `IMPORTED` 和 `pending: False`，新版应已启动。若仍是 `pending: True`，请先等原命令结束。若命令已中断，请按下方步骤处理。旧版保持停止，避免重复回复消息或执行定时任务。打开 `Data/openclaw/migration/result.json`，核对 `history`，查看 `review` 中列出的原因和处理建议。打开一条熟悉的旧对话，发送一条无敏感信息的测试消息，并核对模型、文件、技能、渠道权限和定时任务。

**检查历史附件。** 如果已完成迁移，升级到 Chart 3.0.5 即可，无需再次迁移。打开一条曾读取过附件的旧对话，请助手重新分析该文件。默认 SSH 沙盒下，助手可以在原对话中沿用之前的 `read` 路径，读取工作区副本。原消息和工具记录保持不变。如果读取失败，请在文件中查看 `Data/openclaw/agent/live/workspace/` 下的 `imported-attachments` 或带后缀的同名目录，将相对于工作区的文件路径发给助手。

### 迁移没有完成怎么办？

先保留两个应用及迁移文件，在应用市场查看运行状态。请 Lares 检查迁移状态，或运行 `python3 migrate.py openclaw status`。

- **预检查失败**时，本次操作尚未停机。核对账号、应用来源、版本、脚本校验值和聊天数据库。没有历史记录时可以直接使用新版。
- **迁移中断或超时**。新版可能仍在导入。保留两个应用和迁移文件，检查网络、可用空间和应用状态。不要同时启动第二次迁移。如果状态为 `IMPORTED` 且 `pending: False`，直接检查迁移结果。等上一次命令结束且新版启动完成后，如果仍显示 `IMPORTED` 和 `pending: True`，可再次执行同一迁移命令，核对回执并完成清理。数据不会重复导入。
- **迁移被拒绝（`REJECTED`）**。先查看 `Data/openclaw/migration/result.json`。如果新版校验失败，应用会尝试恢复迁移前的新版数据。若看到 `previousFailure: native`，请先检查 `failedReason`。恢复原数据不代表迁移成功。
- **重新发起迁移**。如果上次导入在切换数据前被拒绝，请先解决报错提示的问题，升级新版应用或重启新版一次，再查询状态。系统不会自动重试。只有显示 `FRESH` 且 `pending: False` 时，才重新备份两个应用，通过 Lares 或原有 CLI 重新发起并确认迁移。
- **仍然被拒绝或回执不匹配（`Receipt mismatch`）**。停止重试，保留所有迁移文件。联系技术支持时只提供失败阶段和状态，不要发送压缩包、密钥或完整日志。

### 切回旧版或撤销迁移

**只想继续用旧版**时，先备份最近的改动，停止 **OpenClaw**，再启动旧版即可，无需回退。两个应用后续的改动不会互相同步。

**想恢复 OpenClaw 迁移前的档案**时，先备份新版当前数据，保持旧版停止。任选一种方式撤销迁移。

- 使用 Lares 时，发送下方消息。先核对卡片中的目标应用和回退影响，再于 10 分钟内选择**确认回退**（Confirm rollback）并提交。要保留当前档案，选择**取消**（Cancel）。
- 使用 CLI 时，运行 `python3 migrate.py openclaw rollback`，核对预览后输入 `ROLLBACK openclaw`。

> 帮我把 OpenClaw（openclaw）回退到迁移前的状态。按目标应用的市场说明预览回退，请显示原生单选确认卡片，等我选择。

回退仅恢复新版的 Agent 档案。沙盒里安装的软件、Olares CLI 登录状态和应用设置不会随之还原。命令成功结束并显示 `ROLLED_BACK` 后，请确认新版已启动，旧版仍保持停止。导入后的档案保存在 `Data/openclaw/agent/rolled-back/`。请保留该目录。为保护这份归档，工具会阻止再次导入。

## 控制文件访问

在 Olares 设置中打开**应用**，选择 **OpenClaw**，进入**管理环境变量**。仅在确有需要时开启 `ALLOW_HOME_DIR_ACCESS` 或 `ALLOW_EXTERNAL_DIR_ACCESS` 并应用更改。普通聊天无需开启。

这两项权限分别允许 SSH 沙盒读写 `/home/userdata/home/` 和 `/home/userdata/external/`。请按需授权。

### 与沙盒交换文件

只需处理单个文件时，打开**沙盒附件**，点击**上传到沙盒**，选择不含敏感信息且不超过 8 MiB 的 CSV 文件。点击**复制路径**，将复制的相对路径（例如 `exchange/orders.csv`）粘贴到聊天中，让助手汇总文件内容并保存到 `exchange/result.csv`。在面板中输入 `result.csv`，点击**下载文件**。不同对话共用这个交换目录。

要检查 Homebrew，可让助手在 SSH 沙盒中运行 `brew --version`。网页终端使用独立的运行环境。通过 Homebrew、pip、uv 或 npm 安装依赖时，只选择可信的软件包。

## 助手没有回复怎么办？

- 回到 **Router** 的 **Default models** 页面。如果 `default-chat` 不可用，等待模型启动，或选择已运行的模型。看到 **Callable** 后重新发送消息。
- 如果页面要求输入令牌，请核对 Chart 版本，确认已登录 Olares，再从启动台重新打开 **OpenClaw**。不要把令牌粘贴到聊天框。
- 如果聊天正常，但终端返回 `503`，请重新登录。若问题仍在，请管理员检查应用入口服务能否解析应用域名并通过 HTTPS 访问。不要公开终端端口。
