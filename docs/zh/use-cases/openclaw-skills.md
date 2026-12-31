---
outline: [2, 3]
title: 管理 OpenClaw 技能和插件
description: 查看 OpenClaw 可用的技能，从 ClawHub 安装技能或手动上传自己的技能，并在 Olares 上管理插件设置。
head:
  - - meta
    - name: keywords
      content: Olares, OpenClaw, 技能, 插件, ClawHub, 会议纪要, 购物清单, SKILL.md
app_version: "3.0.2"
doc_version: "1.0"
doc_updated: "2026-12-31"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/openclaw-skills.md)为准。
:::

<script setup>
import { withBase } from 'vitepress'
</script>

# 管理 OpenClaw 技能和插件

技能告诉 OpenClaw 如何处理一类经常遇到的任务，例如从会议记录中整理出决议和待办事项。插件则让 OpenClaw 能够使用其他工具或服务，例如通过 SearXNG 搜索网页。

## 学习目标

- 查看哪些技能可用，找出缺少的依赖。
- 从 ClawHub 安装技能或手动上传自己的技能。
- 在对话中使用技能。
- 查看插件状态并修改插件设置。

## 前提条件

- Olares 1.12.8 或更高版本。
- 已安装 [OpenClaw](openclaw.md#安装-openclaw)，并能使用支持工具调用的模型[在浏览器中对话](openclaw.md#与-openclaw-对话)。

## 查看可用技能

OpenClaw 自带一组技能。安装新技能前，可以先看看现有技能能否满足需求。

1. 从启动台打开 **OpenClaw CLI (SSH)**。
2. 运行以下命令，列出已安装的技能及其用途。

   ```bash
   openclaw skills list
   ```

3. 找到适合当前任务的技能，查看 **Status** 列。

   - `ready` 表示已满足该技能的使用条件。
   - 如果显示 `needs setup`，运行以下命令，在 **Missing requirements** 下查看缺少的依赖。

     ```bash
     openclaw skills check
     ```

4. 要查看某个技能的详细信息，运行以下命令。将 `blogwatcher` 替换为 **Skill** 列中的技能名称。

   ```bash
   openclaw skills info blogwatcher
   ```

5. 查看命令输出。

   - **Visible to model**：`yes` 表示 OpenClaw 可以在对话中找到该技能。
   - **Requirements**：标有 `✗` 的项目表示尚未满足的要求。例如，`Binaries: ✗ blogwatcher` 表示需要安装 `blogwatcher` 命令行工具。

如果技能在对话中执行任务时需要某个命令行工具，请[在 SSH 沙盒中安装该工具](openclaw-sandbox-tools.md#在沙盒中安装依赖)。

## 安装技能

如果已有技能文件夹，可以[通过文件管理器手动上传](#手动上传技能)。也可以在 [ClawHub](https://clawhub.ai/) 上搜索适合当前任务的技能。

### 从 ClawHub 安装技能

下面以 `meeting-notes-to-actions` 为例，用它整理野餐筹备会的会议记录。

1. 在 **OpenClaw CLI (SSH)** 中，按任务关键词搜索技能。

   ```bash
   openclaw skills search "meeting notes"
   ```

2. 阅读技能说明并核对发布者。不同发布者的技能可能同名，安装时请使用搜索结果开头包含发布者名称的完整标识。

   ```bash
   openclaw skills install @manteclaw/meeting-notes-to-actions
   ```

3. 查看 **ClawHub Security Audit** 中的安全检查结果。如果你信任该技能并决定安装，在 **Proceed with installation?** 提示下输入 `y`，按回车确认。
4. 终端显示 `Installed` 后，运行以下命令，确认技能状态为 **Ready**，且 **Visible to model** 为 `yes`。

   ```bash
   openclaw skills info meeting-notes-to-actions
   ```

### 手动上传技能

OpenClaw 会在工作区的每个技能文件夹中查找 `SKILL.md` 文件。本例使用 `grocery-aisles` 按超市货区整理购物清单，把冷藏和冷冻商品排在最后。

1. 在电脑上准备好技能文件夹。要使用本例，创建名为 `grocery-aisles` 的文件夹，将 <a :href="withBase('/examples/openclaw/grocery-aisles/SKILL.md.txt')" download="SKILL.md">SKILL.md</a> 直接保存到该文件夹中。
2. 从启动台打开文件管理器，进入**数据** > **openclaw** > **agent** > **live** > **workspace** > **skills**。如果没有 `skills` 文件夹，在 `workspace` 下新建并打开它。
3. 将电脑上的整个技能文件夹拖入文件管理器。上传后，本例中的文件在 `skills` 下的路径应为 `grocery-aisles/SKILL.md`。
4. 在 **OpenClaw CLI (SSH)** 中运行以下命令，确认技能状态为 **Ready**，且 **Visible to model** 为 `yes`。如果上传的是自己的技能，请将 `grocery-aisles` 替换为对应的技能名称。

   ```bash
   openclaw skills info grocery-aisles
   ```

## 在对话中使用技能

OpenClaw 可以根据你的需求选择合适的技能。直接描述想完成的任务即可，无需指定技能名称。

1. 从启动台打开 **OpenClaw**，点击 **New session**。
2. 描述你的任务。根据刚才安装的技能，任选一个示例试试。

   - 如果安装了 `meeting-notes-to-actions`，可以让助手整理野餐筹备会的会议纪要。

     ```text
     帮我把下面这段会议记录整理成一份给野餐筹备组看的简短纪要。

     大家定在周六中午 12 点到河滨公园野餐。Maya 负责在周二前预订野餐桌，
     Ben 负责在周五前订餐。下雨的话还得有个备选方案。
     有人提议去社区活动中心，但还没定下来。
     ```

   - 如果安装了 `grocery-aisles`，可以让助手整理购物清单。

     ```text
     帮我整理一下这份购物清单，去超市时就不用来回跑了。

     冰淇淋、2 个苹果、洗洁精、一条面包、酸奶、一袋大米、再加 3 个苹果、冷冻豌豆。
     ```

3. 在对话中找到 `Read skill`，查看后面显示的技能名称，确认 OpenClaw 使用了哪个技能。
4. 查看回复。会议纪要中，雨天备选方案应列为待定事项。购物清单中，苹果应合并为一项，共 5 个，冷冻商品应单独列在最后。

## 查看和修改插件设置

如果服务地址变更或你更换了 API 密钥，需要更新插件设置，才能让 OpenClaw 重新连接。下面以修改已用于网页搜索的 SearXNG 服务地址为例。

1. 在 **OpenClaw CLI (SSH)** 中列出插件。

   ```bash
   openclaw plugins list
   ```

2. 根据 **ID** 找到插件，例如 `searxng`，查看 **Status** 列，确认是否已启用。
3. 启动插件配置向导。

   ```bash
   openclaw configure --section plugins
   ```

4. 看到 **Select plugin to configure** 时，输入插件名称的一部分，选中插件并按回车。配置 SearXNG 时，选择 `@openclaw/searxng-plugin`。
5. 按提示更新连接设置。如果使用 SearXNG，[复制新的端点地址](openclaw-web-access.md#获取-searxng-端点地址)，替换原来的 **SearXNG Base URL**。
