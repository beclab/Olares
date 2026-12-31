---
outline: [2, 3]
description: 在 Olares 上为 Hermes Agent 搜索、检查和安装技能，启用 QQ Bot 等可选插件并确认启用状态。
head:
  - - meta
    - name: keywords
      content: Olares, Hermes Agent, 技能, 插件, QQ Bot, 终端
app_version: "3.0.1"
doc_version: "1.0"
doc_updated: "2026-12-31"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/hermes-skills.md)为准。
:::

# 管理 Hermes Agent 技能和插件

技能让 Hermes 按照一组指令处理重复性任务，例如根据家人的偏好规划行程。插件让 Hermes 接入其他工具或服务。

## 学习目标

- 搜索、检查并安装技能。
- 安装并启用插件，检查插件状态。

## 前提条件

- Olares 1.12.8 或更高版本。
- 已在 Olares 上[安装 Hermes Agent](hermes.md#安装-hermes-agent)。

## 安装技能

1. 在 Hermes 对话中展开右侧边栏，点击 **+**，选择 **Terminal**。

   如果你正在终端中与 Hermes 对话，请先输入 `/exit` 返回命令行。

2. 查看已安装的技能。

   ```bash
   hermes skills list
   ```

3. 按关键词搜索技能。以下示例用 `csv` 搜索处理 CSV 文件的技能。

   ```bash
   hermes skills search csv
   ```

4. 从搜索结果中复制技能 ID，用它替换下面的 `SKILL_ID`，查看技能中的指令。

   ```bash
   hermes skills inspect SKILL_ID
   ```

5. 确认来源可信且指令符合需求后，使用相同的技能 ID 安装技能。

   ```bash
   hermes skills install SKILL_ID
   ```

6. 再次运行 `hermes skills list`，确认列表中已有该技能。

## 安装和启用插件

全新安装的 Hermes Agent 默认禁用 Google Gemini、Hermes Mobile、QQ Bot 和 Weixin。下面以 QQ Bot 为例，介绍如何安装和启用插件。

1. 在 Hermes 对话中展开右侧边栏，点击 **+**，选择 **Terminal**。

   如果你正在终端中与 Hermes 对话，请先输入 `/exit` 返回命令行。

2. 查看插件的当前状态。

   ```bash
   hermes plugins list
   ```

3. 如果 QQ Bot 尚未启用，运行以下命令安装并启用插件。

   ```bash
   hermes plugins install qqbot --enable
   ```

4. 再次运行 `hermes plugins list`，确认 QQ Bot 已启用。

   要在 QQ 中与 Hermes 对话，还需要单独配置机器人账号。

## 了解更多

- [创建和复用技能](hermes.md#创建和复用技能)
- [使用 Hermes Agent 管理 Olares](hermes-olares-skills.md)
- [Hermes Agent 官方技能文档](https://hermes-agent.nousresearch.com/docs/user-guide/features/skills)
