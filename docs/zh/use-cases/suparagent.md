---
outline: [2, 3]
description: 在 Olares 上配置 Suparagent，通过 Router 接入模型，设置智能体工具和引擎，并在卸载前备份数据。
head:
  - - meta
    - name: keywords
      content: "Olares, Suparagent, Olares Router, default-chat, Claude Code, AI 智能体, 配置"
app_version: "0.0.13"
doc_version: "1.0"
doc_updated: "2026-12-16"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/suparagent.md)为准。
:::

# 在 Olares 上配置 Suparagent

Suparagent 可以创建拥有独立指令、文件和记忆的 AI 智能体。团队负责人可以向其他智能体分派任务，再汇总结果。

## 安装 Suparagent

Suparagent 需要运行 Olares 1.12.7 或更高版本的 AMD64 设备。首次启动时需要访问互联网，以下载 Claude Code。

1. 打开应用市场，找到 Suparagent 并开始安装。
2. 将 **OWNER_PASSPHRASE** 设为至少 10 个字符，完成安装。
3. 打开 Suparagent，使用该口令登录。

本地文件和命令工具默认开启。可以在 [Olares 应用环境变量](../manual/olares/settings/manage-app-env.md#编辑应用专属变量)中修改 `LOCAL_TOOLS_ENABLED`。

## 选择模型

:::info 本地或云模型
Suparagent 使用 Router 的 `default-chat`。在 Router 中选择本地或云模型，即可决定推理在哪里运行。
:::

1. 在 [Router 的 **Default models** > **Chat**](olares-router.md#选择系统默认名) 中选择支持工具调用的模型，等待显示 **Callable**。
2. 在 Suparagent 中打开 **Settings** > **Engines**，确认 **OpenAI-compatible** 和 **Claude** 显示 **Ready**。如果 **OpenAI-compatible** 缺少 Router 连接，请[手动配置](#手动连接-router)。

## 配置团队

:::info Olares 上的 Claude 引擎
**Claude** 引擎通过 Claude Code 分派任务。它的 **Sonnet**、**Opus** 和 **Haiku** 选项都使用 Router 的 `default-chat`，无需另行登录 Anthropic 账号。
:::

1. 点击 **Agents** 旁的 **+**。在 **Basics** 中填写成员名称和职责指令，在 **Model & behavior** 中选择 **OpenAI-compatible**，点击 **Save**。重复此步骤创建其他成员。
2. 再创建一个名为 `Coordinator` 的智能体，填写分派工作的指令，在 **Model & behavior** 中选择 **Claude**。
3. 在同一标签页中勾选 **Team lead (Chief of Staff)**，选择团队成员，点击 **Save**。
4. 点击 `Coordinator` 旁的 **+**。在输入框下方的模型选择器中选择 **Claude** > **Sonnet**，再发送任务。
5. 打开 **Team & Rooms** > **Team coordination** > **Work** 查看已分派的任务。成员返回结果后，负责人会在对话中继续回复。

有关智能体角色和协作方式，参见 Suparagent 文档中的[智能体、团队和讨论空间](https://suparagent.ai/docs/agents-teams-rooms/)。

## 手动连接 Router

自动配置未能将 **OpenAI-compatible** 接入 Router 时，按以下步骤操作。

1. 复制 Router 的浏览器地址，只保留协议和域名，再加上 `/v1`：

   ```text
   https://<router-host>/v1
   ```

2. 打开 **Settings** > **Engines** > **OpenAI-compatible**，填写：

   | 字段 | 值 |
   | --- | --- |
   | **Base URL** | 上述完整地址 |
   | **Default model** | `default-chat` |
   | **API key** | Olares 内部连接留空 |

3. 点击 **Save engine**，确认显示 **Ready**，再为智能体选择该引擎。

如果需要移除已保存的 API key，请先点击 **Forget settings**，再填写上述配置。对于同一个 URL，密钥字段留空会保留旧密钥。

## 常见问题

### 为什么智能体只回复文字，没有分派任务？

会话显示 **chat only** 时，使用的是不支持任务委派的 **OpenAI-compatible**。在当前会话中选择 **Claude** > **Sonnet**，重新发送任务。

### 为什么消息很短，也会提示 “Prompt is too long”？

请求还包含智能体指令和工具定义。根据可用内存和显存，[调整模型引擎的上下文长度](llm-base-apps.md#修改上下文长度或引擎显存比例)，使其能够容纳输入和最大输出。

### 模型加载时返回 503，怎么办？

检查 Router 的 **Default models** > **Chat** 实际选中了哪个模型，等待该模型显示 **Callable**。修改上下文长度可能触发重新加载。若一直无法完成，检查模型日志是否报显存不足。

### 请求返回 421 和 Olares 页面，怎么办？

Router 可能还在安装或重启。等待 Router 可以打开后，再重新发送任务。

## 卸载注意事项

:::warning
即使保留应用文件，卸载时也会删除 Suparagent 的 PostgreSQL 数据库。
:::

请管理员同时备份数据库和文件管理器中的**应用** > **数据** > **suparagent** 目录，包括 `.suparagent/token.key`。Suparagent 的内置备份不包含 PostgreSQL。
