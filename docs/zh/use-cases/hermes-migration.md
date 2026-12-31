---
outline: [2, 3]
description: 在 Olares 上备份新旧两个 Hermes Agent 应用，使用 Lares 或 Olares CLI 迁移旧版的对话、文件、记忆和自定义技能，并检查迁移结果。
head:
  - - meta
    - name: keywords
      content: Olares, Hermes Agent, Hermes Agent (Legacy), Lares, Olares CLI, 数据迁移, 聊天记录, 备份, 回退
app_version: "3.0.1"
doc_version: "1.0"
doc_updated: "2026-12-31"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/hermes-migration.md)为准。
:::

# 从旧版 Hermes Agent 迁移数据

Hermes Agent 1.0 在设计上做了重大调整，部分变更与旧版不兼容。为适应这些变化，Olares 重新设计了 Hermes Agent 的部署方案。

新的部署方案不支持从 [Hermes Agent (Legacy)](hermes-legacy.md) 直接升级，因此 Olares 将新版 **Hermes Agent** 作为独立应用发布。两个应用的数据相互独立，你可以先试用新版，不影响旧版的正常使用。

如果想继续使用旧版中的数据，你可以将聊天记录、聊天附件、工作区文件、记忆和自定义技能迁移到新版。如果不需要旧数据，直接[安装新版 Hermes Agent](hermes.md#安装-hermes-agent) 即可，无需迁移。

## 前提条件

- **Hermes Agent (Legacy)**（chart 2.x.x）中有你要迁移的数据。更早的旧版应用（chart 1.x.x）在应用市场中可能仍显示为 **Hermes Agent**。
- 你已[安装新版 **Hermes Agent**](hermes.md#安装-hermes-agent)（chart 3.x.x），并至少打开过一次该应用。迁移前，请将新版 Hermes Agent 更新到最新版本。
- 新旧两个应用已安装在同一台 Olares 设备上。迁移不支持克隆应用。
- 当前 Olares 账号能管理这两个应用，并有权访问它们的文件和设置。
- 旧版 `Data/hermesagent/home/` 目录生成的 ZIP 压缩包不能超过 5 GiB。新版导入时会跳过依赖缓存，但打包时包含的缓存仍计入 ZIP 大小。筛选后最多可导入 100,000 个文件，这些文件解压后合计不能超过 5 GiB。请为解压和保存回滚副本预留额外空间。

## 迁移前的准备

在备份两个应用的数据之前，先完成以下检查。

1. **记录环境变量**：如果你修改过旧版或新版的环境变量，请打开 Olares 设置，进入**应用**，选择相应的应用，点击**管理环境变量**，分别记录各应用中修改过的值。普通配置可以截图保存，密钥请保存在密码管理器中。
2. **检查消息渠道和定时任务**：迁移完成后新版一启动，Hermes 就可能在 Discord 等已连接渠道中回复消息，并按原计划运行定时任务。如果你想在恢复这些功能前先检查新版设置，请在旧版中关闭相关消息渠道或暂停定时任务。检查完新版设置后，你可以再重新开启这些功能。
3. **等待正在执行的任务完成**：等两个应用中正在执行的任务全部完成。

## 备份新旧两个应用的数据

迁移前，先在文件管理器中备份两个应用的数据，以便需要时恢复。每个应用的数据都保存在以其应用 ID 命名的文件夹中。

- **Hermes Agent (Legacy)**：`Data/hermesagent/`
- **Hermes Agent**：`Data/hermesagent2/`

备份中可能包含登录凭据等敏感信息，请将备份存放在两个应用目录之外的私密文件夹中，并为两份备份和旧版数据的临时副本留出足够的可用空间。

1. 打开应用市场，进入**我的 Olares**，分别在两个应用的操作菜单中选择**暂停**，等待两个应用都停止运行。
2. 打开文件管理器，进入**首页**，新建一个私密备份文件夹，例如 `Hermes-backup`。
3. 进入**应用** > **数据**，右键点击旧版的数据文件夹 `hermesagent`，选择**复制**。
4. 返回**首页**，打开备份文件夹，选择**粘贴**。
5. 重复第 3、4 步，将新版的数据文件夹 `hermesagent2` 复制到同一个备份文件夹中。
6. 检查两份备份。
   - **旧版**：确认存储聊天记录的 `hermesagent/home/state.db` 文件大小大于 0 字节。
   - **新版**：打开 `hermesagent2/migration/README.md`，确认可以正常读取备份中的文件。

   如果有文件被跳过或无法访问，请先联系管理员处理。

## 迁移数据

:::warning 迁移会替换新版中的数据和设置
旧版的数据和设置会覆盖新版现有的数据和设置。两个应用的数据不会合并，旧版会保留原始数据。
:::

检查完两份备份后，你可以在 [Lares](#方式一-使用-lares) 对话中将旧版数据迁移到新版，也可以在终端中使用 [Olares CLI](#方式二-使用-olares-cli) 完成迁移。每次只能使用一种迁移方式。

两种方式都会先显示迁移预览，列出来源应用和目标应用。核对预览后，确认迁移即可开始传输数据，也可以直接取消而不改动任何数据。

### 方式一：使用 Lares

1. 从启动台打开 Lares，新建对话，选择 **Glimmer 1.5 NVFP4 (Basalt)** 或其他[支持工具调用的模型](lares.md#准备模型)。
2. 复制并发送以下提示词，保留其中的两个应用 ID。

   如果 Lares 找不到迁移说明，请告诉它文件路径为 `drive/Data/hermesagent2/migration/README.md`。

   ```text
   Preview the data migration from hermesagent to hermesagent2 using the guide in Olares Files.
   ```

3. 如果 Lares 提示你选择应用，来源选 `hermesagent`，目标选 `hermesagent2`。这一步仅确定迁移方向。
4. 等待 Lares 根据应用市场中新版应用的信息校验迁移脚本。如果校验失败，或 Lares 建议手动复制数据，请停止操作。
5. 在确认卡片上核对来源是否为 `hermesagent`，目标是否为 `hermesagent2`。留意卡片上有关替换新版数据和设置的提示。凭据、消息渠道和定时任务也可能一并迁移。
6. 确定迁移后，在生成预览后的 10 分钟内选择 **Confirm migration**，点击 **Submit**。如果确认卡片未显示或已过期，请先让 Lares 查询迁移状态，再请求生成新的预览。直接回复文字无法确认迁移。

   如果迁移方向有误、无法确定，或你只想预览，请选择 **Cancel**，点击 **Submit**。等 Lares 确认取消后，你可以在应用市场中重新启动旧版，让新版保持停止状态。

7. 等待 Lares 提示迁移完成（`IMPORTED`），然后[检查迁移后的数据](#在新版-hermes-agent-中检查数据)。

### 方式二：使用 Olares CLI

<!-- 维护说明：ZIP 和 public/skills/olares-agent-migration/ 以 beclab/Olares #4708（4327cd03f9310278d5d119b5ce0266866ecc2046）为基础，其中 scripts/hermes_transfer.py 取自 Above-Os/terminus-apps #5231（ce3d7f5b9953831cc22d35dd5ab0057edfff2841）的 hermesagent2/migration/migrate.py。发布前，使用已上架 chart 的 MIGRATION_SHA256 核对这两处的脚本，并同步更新中英文说明。 -->

1. 开始前，请确认已在电脑上完成以下准备工作。
   - 已安装 Python 3。如果在 Windows 上使用 `python` 启动 Python 3，请将后续命令中的 `python3` 换成 `python`。
   - 已[安装 Olares CLI](../developer/cli-install.md)，并使用能管理新旧两个应用的账号登录。
2. 下载并解压[迁移工具](/skills/olares-agent-migration.zip)。在解压后的 `olares-agent-migration/scripts` 目录中打开终端。
3. 查询迁移状态。

   ```bash
   python3 migrate.py hermes status
   ```

   首次迁移前，状态应为 `Status: FRESH pending: False`。如果显示 `pending: True`，请等待上一次命令执行完毕。如果命令中断或超时，请先[检查迁移状态](#处理迁移中断)，再决定下一步操作。

4. 运行以下命令预览迁移方案。工具会等待你确认后再执行迁移。

   ```bash
   python3 migrate.py hermes migrate
   ```

5. 先查看终端中是否显示 `MARKET VERIFIED`，确认迁移脚本已通过校验。如果校验失败，请停止操作。校验通过后，在预览中核对 **Source** 行的应用 ID 是否为 `hermesagent`，**Target** 行的应用 ID 是否为 `hermesagent2`。以下示例中的 `<version>` 表示对应应用的 chart 版本号。

   ```text
   Source: Hermes Agent (Legacy) hermesagent <version> stopped
   Target: Hermes Agent hermesagent2 <version> running
   No independent backup is created. Back up both apps yourself. Both stop. The old app stays stopped.
   Replace target, keep rollback copy. Credentials may transfer.
   Type MIGRATE hermesagent2 to proceed, Enter to cancel >
   ```

6. 看到提示后，在 10 分钟内输入 `MIGRATE hermesagent2` 并按回车开始迁移。如需取消，直接按回车即可。
7. 等待迁移完成。迁移成功后，终端会显示 `IMPORTED` 以及已迁移的消息数和会话数。例如：

   ```text
   IMPORTED {'messages': 92, 'sessions': 8}
   ```

8. 再次运行以下命令，检查迁移状态。

   ```bash
   python3 migrate.py hermes status
   ```

   确认输出中显示 `Status: IMPORTED pending: False`。

## 在新版 Hermes Agent 中检查数据

迁移完成后，新版会自动启动，旧版会保持停止状态，以免重复回复消息或重复执行定时任务。接下来，查看迁移报告，再到新版中试试你常用的功能。检查完之前，请保留两份备份。

1. 打开应用市场，进入**我的 Olares**，确认新版正在运行，旧版已停止。
2. 在文件管理器中打开 `Data/hermesagent2/migration/result.json`。在 `history` 下核对会话数和消息数，在 `review` 下查看是否存在冲突、缺少权限或需要调整的设置。
3. 打开新版 Hermes Agent，检查你常用的功能是否正常，例如聊天、文件访问、记忆和自定义技能。

:::details 检查消息渠道权限和 API 密钥
- 如果你使用了消息渠道，请确认机器人已连接，且只有获授权的用户才能使用。
- 如果你使用 OpenAI 或 Anthropic，请确认 Hermes 使用的是你预期的 API 密钥。通过 Olares 集成配置的密钥优先于旧版 `.env` 文件中的密钥。
- 如果你曾通过旧版的 Gateway API 接入 Open WebUI 等应用，请先[在新版中配置 Gateway API](hermes.md#将-hermes-agent-接入其他应用)，再将这些应用的连接地址改为新版的端点地址，并填入你为 `GATEWAY_CHAT_KEY` 生成的密钥。
:::

确认数据无误后，可以继续参考 [Hermes Agent 使用指南](hermes.md)，配置消息渠道或连接其他应用。

## 处理迁移中断

如果迁移未完成，请先查看迁移状态，再根据具体情况选择处理方法。

你可以让 Lares 查询迁移状态，或在迁移工具的 `scripts` 目录下运行 `python3 migrate.py hermes status`。

- **迁移在初始检查阶段中断**。此时尚未传输任何数据。如果你使用 Olares CLI，终端中可能会显示 `Stopped during preflight.`。请核对账号权限、两个应用的版本和安装来源、迁移脚本的 SHA-256 校验值以及旧版的聊天数据库。
- **迁移中断或超时**。新版可能仍在导入数据。请保留两个应用和所有迁移文件，检查网络连接和剩余存储空间，并在应用市场中查看两个应用的运行状态。上一次迁移尚未结束时，请勿再次发起迁移。
  - 如果显示 `IMPORTED` 且 `pending: False`，请[在新版中检查数据](#在新版-hermes-agent-中检查数据)。
  - 如果显示 `IMPORTED` 且 `pending: True`，请等上一次命令执行完毕、新版启动完成后，再次查询状态。如果仍显示 `IMPORTED` 且 `pending: True`，请再次执行相同的迁移命令，核对回执并完成清理。这一步不会重复导入数据。
- **新版拒绝导入（`REJECTED`）**。在文件管理器中打开 `Data/hermesagent2/migration/result.json`。如果看到 `previousFailure: native`，请先查看 `failedReason`。如果校验失败，新版会尝试恢复迁移前的数据。即使恢复成功，也不代表迁移成功。

  如果新版在切换到导入的数据之前就拒绝了导入，请先解决报错中提到的问题，再升级新版应用或将其重启一次，然后重新查询状态。应用不会自动重试。只有当状态为 `FRESH` 且 `pending: False` 时，才可以重新备份两个应用，然后通过 Lares 或 Olares CLI 再次发起并确认迁移。
- **导入再次被拒绝或出现 `Receipt mismatch`**。请停止重试并保留所有迁移文件。回执不匹配表示迁移脚本无法确认返回的结果是否对应本次迁移。联系技术支持时，只提供失败的步骤和状态，请勿发送压缩包、密钥或完整日志。

## 切回旧版或回滚迁移

切回旧版不会改变两个应用中已有的数据。回滚迁移会将新版的数据和设置恢复到迁移前的状态，且回滚后无法再次迁移。

### 切回旧版

如果你更习惯用旧版，并且设备上仍保留着旧版应用及其原有数据，就可以直接在应用市场中切回旧版，无需回滚迁移。

重新打开旧版后，你看到的是迁移前的数据。迁移完成后，你在任意一个应用中新增或修改的内容只保留在该应用中，不会同步到另一个应用。

1. 打开应用市场，进入**我的 Olares**，停止新版 **Hermes Agent**。
2. 等新版停止运行后，启动旧版应用。

### 回滚迁移

如果你想继续使用新版，但需要找回迁移时被替换的数据，可以通过 Lares 或 Olares CLI 回滚迁移。

- **回滚会恢复**新版在迁移前的聊天记录、记忆、技能和助手设置。
- **回滚不会恢复**迁移前的沙盒软件包、Olares CLI 登录状态或 Olares 设置中的应用配置。

:::warning 回滚后无法再次迁移
回滚时，Hermes 会将已导入的数据和你在迁移后所做的改动一并归档。为保护这份归档，迁移工具会阻止再次导入。如果需要再次迁移，请联系技术支持。
:::

1. 在文件管理器中备份新版的 `Data/hermesagent2/` 文件夹，并让旧版保持停止状态。
2. 选择一种方式预览回滚方案。

   - 在 Lares 中新建对话，发送以下提示词。

     ```text
     帮我把 Hermes Agent（hermesagent2）回退到迁移前的状态。按目标应用的市场说明预览回退，请显示原生单选确认卡片，等我选择。
     ```

   - 如果使用 Olares CLI，在[迁移工具的 `scripts` 目录](#方式二-使用-olares-cli)下运行以下命令。

     ```bash
     python3 migrate.py hermes rollback
     ```

     终端会显示当前迁移状态和回滚预览。以下示例中的 `IMPORTED` 表示上一次迁移已完成。此时回滚尚未开始。

     ```text
     Status: IMPORTED pending: False
     ...
     Source: Hermes Agent (Legacy) hermesagent <version> stopped
     Target: Hermes Agent hermesagent2 <version> stopped
     ...
     Restore pre-import target and archive all post-import changes.
     Type ROLLBACK hermesagent2 to proceed, Enter to cancel >
     ```

3. 核对预览，确认要将新版 **Hermes Agent**（`hermesagent2`）恢复到迁移前的状态。请在 10 分钟内确认或取消。
   - 在 Lares 中，选择 **Confirm rollback** 或 **Cancel**，点击 **Submit**。
   - 在终端中，输入 `ROLLBACK hermesagent2` 并按回车确认。直接按回车即可取消。
4. 等待回滚完成。如果你使用的是 Olares CLI，回滚成功后，终端会显示以下信息。

   ```text
   ROLLED_BACK {}
   Pre-import target restored. Changes since import are archived in agent/rolled-back.
   ```

5. 在应用市场中确认新版正在运行，旧版已停止。打开新版，检查数据和设置是否已恢复到迁移前的状态。

   请保留 `Data/hermesagent2/agent/rolled-back/` 下归档的数据和设置。
