---
outline: [2, 3]
description: 在 Olares 上使用 Suparagent 整理会议记录。通过 Router 接入默认聊天模型，让团队负责人分派任务，再核对每项待办的负责人和截止时间。
head:
  - - meta
    - name: keywords
      content: "Olares, Suparagent, Olares Router, default-chat, Claude Code, AI 智能体, 会议记录, 待办清单, 任务委派"
app_version: "0.0.12"
doc_version: "1.0"
doc_updated: "2026-12-14"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/suparagent.md)为准。
:::

# 用 Suparagent 把会议记录整理成待办清单

会议结束后，哪些事已经定了，谁来做，什么时候完成？有些事项可能还没人认领，有些只是会上提过的建议。

你可以在 Suparagent 中创建两个 AI 智能体，让它们分工协作。一个负责从会议记录中提取待办事项，另一个担任团队负责人，找出还需要确认的信息，起草一条发给参会者的跟进消息。

## 学习目标

- 让 Suparagent 通过 Olares Router 自动接入默认聊天模型。
- 为整理会议记录的智能体设置一套可重复使用的指令。
- 让团队负责人分派任务，并对照原始记录核对结果。

## 前提条件

- 一台运行 Olares 1.12.7 或更高版本的 AMD64 设备。
- 一个正在运行且支持工具调用的聊天模型，可通过 [Olares Router](olares-router.md#选择系统默认名) 的 `default-chat` 调用。
- 设备可以访问互联网，以便首次启动时下载 Claude Code。

## 安装 Suparagent

1. 打开 Router，进入 **Default models**，查看 **Chat** 一行是否显示 **Callable**。如果尚未就绪，选择一个支持工具调用的聊天模型，等待状态变为 **Callable**。安装和使用 Suparagent 期间，请保持模型运行。
2. 打开应用市场，搜索「Suparagent」。
3. 点击**获取**，再点击**安装**。
4. 在 **OWNER_PASSPHRASE** 中设置至少 10 个字符的登录口令。请妥善保存，稍后登录 Suparagent 时会用到。
5. 本例只需要处理你粘贴到对话中的文字，可以关闭 **LOCAL_TOOLS_ENABLED**。关闭本地文件和命令工具后，团队负责人仍可分派任务。
6. 安装完成后，打开 Suparagent，使用刚才设置的口令登录。

首次启动时，Suparagent 会尝试连接 Router 并下载 Claude Code。连接成功后，Suparagent 会自动使用 `default-chat`，无需手动填写模型地址或 API 密钥。

进入 **Settings** > **Engines**，确认兼容 OpenAI 的引擎显示 `default-chat`，并检查 Claude Code 是否可用。普通对话可以使用兼容 OpenAI 的引擎。本例中的团队负责人需要通过 Claude Code 调用团队工具来分派任务。

## 创建整理会议记录的智能体

1. 打开 **Agents**，点击 **New agent**。
2. 在 **Basics** 中，将 **Name** 设为 `Notes reviewer`。
3. 在指令栏中输入以下内容。

   ```text
   从会议记录中提取待办事项，逐项列出负责人和截止时间。
   如果没有指定负责人，填“待认领”。如果没有明确截止时间，填“待定”。
   把仍在讨论的提议单独列出，不要放进已确认的待办清单。
   ```

4. 进入 **Model & behavior**，选择兼容 OpenAI 的引擎，使用 `default-chat`。
5. 保持 **Team lead (Chief of Staff)** 未勾选，点击 **Save**。

## 让团队负责人分派任务

1. 再次点击 **New agent**，将新智能体命名为 `Coordinator`。在 **Model & behavior** 中选择 Claude Code 作为引擎。
2. 勾选 **Team lead (Chief of Staff)**，再从团队成员列表中勾选 **Notes reviewer**，点击 **Save**。
3. 点击 **Chat with Coordinator**。如果输入框中已有示例文字，先将其替换为以下内容，再发送。

   ```text
   请把下面的完整会议记录交给 Notes reviewer 整理。
   收到结果后，列出待办清单，再起草一条简短的跟进消息，请团队补充缺失的信息。
   只写草稿，不要发送。

   会议记录
   - 米拉会在周四前发出修改后的议程。
   - 利奥负责检查投影仪，会上没定完成时间。
   - 需要有人在周五前订好会议室。
   - 大家讨论了是否要给会议录像，还没做决定。
   ```

4. 打开 **Team coordination** > **Work**，找到分派给 **Notes reviewer** 的任务。即使 Coordinator 已经结束第一轮回复，Notes reviewer 也可能仍在处理任务。
5. 任务完成后，回到与 Coordinator 的对话。它会在同一对话中根据整理结果继续回复。

## 核对清单和跟进消息

对照原始记录，检查清单是否保留了两处待确认的信息。

| 待办事项 | 负责人 | 截止时间 |
| --- | --- | --- |
| 发出修改后的议程 | 米拉 | 周四前 |
| 检查投影仪 | 利奥 | 待定 |
| 预订会议室 | 待认领 | 周五前 |

会议录像仍在讨论中，不应列入待办清单。跟进消息应询问利奥什么时候能检查完投影仪，以及谁能在周五前订好会议室。如果 Coordinator 自行指定了负责人，或把录像当成已定事项，请让它修改草稿，核对后再分享。

## 常见问题

### 为什么找不到 default-chat？

打开 Router，确认聊天模型正在运行。如果首次启动 Suparagent 时模型尚未就绪，请保持模型运行，重启 Suparagent，再到 **Settings** > **Engines** 检查配置。

### 为什么可以聊天，却无法分派任务？

确认 Coordinator 使用 Claude Code，并且 Notes reviewer 已加入它的团队。如果 Claude Code 下载失败，请在网络恢复后重启 Suparagent，重新下载。如果 **Work** 中仍没有任务，请检查 `default-chat` 对应的模型是否支持工具调用。

## 卸载 Suparagent 前的准备

:::warning 备份工作区
即使选择保留应用文件，卸载 Suparagent 时也会删除托管的 PostgreSQL 数据库。要保留智能体、对话和已保存的连接配置，请在卸载前同时备份数据库和应用数据目录，确保备份中包含加密密钥。
:::

## 了解更多

- [使用 Olares Router 作为 AI 网关](olares-router.md)
- [Suparagent 团队与任务委派（英文）](https://github.com/Anil-matcha/suparagent/blob/v0.8.14/docs/TEAMS.md)
