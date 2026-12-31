---
outline: [2, 3]
title: 在 Olares 上使用 OpenClaw
description: 在 Olares 上安装 OpenClaw，使用 Router 的默认聊天模型在浏览器中对话，设置助手的名字、语气和回复方式。
head:
  - - meta
    - name: keywords
      content: Olares, OpenClaw, 个人 AI 助手, Olares Router, 浏览器对话, 个性化设置, 记忆
app_version: "3.0.5"
doc_version: "1.0"
doc_updated: "2026-12-31"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/openclaw.md)为准。
:::

# 在 Olares 上使用 OpenClaw

OpenClaw 是运行在 Olares 设备上的个人 AI 助手。你可以让它搜索网页、管理文件、执行命令，或自动处理日常任务。

OpenClaw 默认使用 Router 中设置的聊天模型，打开浏览器就能开始对话。你也可以将 OpenClaw 接入 [Discord](openclaw-integration.md) 等消息应用，或通过[技能和插件](openclaw-skills.md)扩展它的功能。

:::warning 新旧应用的区别
本文适用于新版 **OpenClaw**（chart 3.x.x）。你可以在应用市场的应用详情页查看 **Chart 版本**。

- 如果你使用的是 **OpenClaw (Legacy)**（chart 2.x.x），请参阅[旧版教程](openclaw-legacy/openclaw.md)。更早的旧版应用（chart 1.x.x）可能仍显示为 **OpenClaw**。
- 新旧两个应用可以同时安装。如果想在新版中继续使用已有的聊天记录和设置，请[迁移数据](openclaw-migration.md)。
:::

## 学习目标

- 在 Olares 上安装并设置 OpenClaw。
- 与 OpenClaw 对话，并按自己的偏好设置助手。

## 前提条件

<span id="初始化-openclaw"></span><span id="准备聊天模型"></span>

- Olares 1.12.8 或更高版本。
- 已在 Router 中将支持工具调用的[本地模型](olares-router.md#使用本地模型)或[云端模型](olares-router.md#使用云端模型)设为 `default-chat`。本文使用以下本地模型。

  | 模型类型 | 模型 | 获取方式 |
  | :--- | :--- | :--- |
  | 聊天 | [Glimmer 1.5 NVFP4 (Basalt)](https://www.olares.com/market/app/market.olares/basaltmuseglimmer15nvfp4) | 从应用市场安装 |

  如果需要进行较长的对话或处理大型文档，建议选择上下文窗口至少为 64K token 的模型。你可以[在 Router 中查看上下文长度](olares-router.md#查看上下文长度)。

  :::tip 默认聊天模型
  打开 Router 的 **Default models** 页面。如果 `default-chat` 对应的模型显示 **Callable**，就可以安装 OpenClaw 了。否则，请管理员[设置默认聊天模型](olares-router.md#选择系统默认名)。更改默认模型会影响所有使用它的应用。
  :::

## 安装 OpenClaw

1. 打开应用市场，搜索“OpenClaw”。
2. 双击 **OpenClaw** 打开详情页，在**信息**面板中确认 **Chart 版本**为 3.x.x。
3. 点击**获取**，然后点击**安装**。安装完成后，启动台会出现两个入口。

   - **OpenClaw** 打开网页界面，你可以在这里与助手对话、处理文件。
   - **OpenClaw CLI (SSH)** 打开终端，你可以在这里运行命令，配置 OpenClaw 或排查问题。

:::tip 运行多个 OpenClaw 助手
Olares 支持克隆应用。如果希望用多个相互独立的 AI 助手处理不同任务，你可以[克隆 OpenClaw 应用](../manual/olares/market/clone-apps.md)。
:::

## 与 OpenClaw 对话

<span id="开始第一次对话"></span>

OpenClaw 会使用你的 Olares 账号自动连接 Gateway，无需输入 Gateway 令牌或手动批准设备配对。

1. 从启动台打开 **OpenClaw**。
2. 等待连接状态变为 **Connected**，对话界面会自动打开。
3. 跟助手打个招呼，或直接问个问题。例如：

   ```text
   你好！你能帮我做些什么？
   ```

## 个性化设置

第一次对话时，OpenClaw 可能会问你想给它起什么名字。你还可以告诉它你喜欢的回复风格，以及它需要遵守的规则。

1. 在同一个对话中，告诉 OpenClaw 如何称呼你、如何回复你。例如：

   ```text
   - 叫我 Bella。用简单易懂的话回答，少用术语，分点列出要点。
   - 你叫 John，说话风趣，喜欢用表情符号。
   - 查看我的日历前要先征得我的同意。不要执行任何涉及资金的操作。
   ```

2. 如果 OpenClaw 追问更多细节，继续回答。在回复中点击 **Changed files**，查看它更新了哪些文件，例如 `IDENTITY.md`、`USER.md` 和 `SOUL.md`。
3. （可选）如果助手没有更新这些文件，直接在对话中让它把你的偏好写入相应文件。
4. 从启动台打开文件管理器，进入**数据** > **openclaw** > **agent** > **live** > **workspace**。
5. 根据修改时间找到最近更新的 `.md` 文件，双击打开，确认其中记录了你的偏好。

:::tip 修改个性化设置
以后想调整这些设置时，可以任选一种方式：

- 在对话中让助手更新规则。
- 从该文件夹下载 `.md` 文件，用文本编辑器修改，再上传并覆盖原文件。
:::

## 后续步骤

- [将 OpenClaw 接入 Discord](openclaw-integration.md)，与助手远程对话。
- [使用 OpenClaw 处理文件](openclaw-files.md)，分析上传的文件或 Olares 上已有的文件。
- [授权 OpenClaw](openclaw-olares-skills.md)，通过对话管理你的 Olares 设备。
- [启用网页搜索](openclaw-web-access.md)，查找最新信息并核对来源。
- [管理技能和插件](openclaw-skills.md)，让 OpenClaw 学会处理新任务并接入其他服务。

## 了解更多

- [将 OpenClaw 接入消息应用](https://docs.openclaw.ai/channels)
- [使用技能教 OpenClaw 处理新任务](https://docs.openclaw.ai/tools/skills)
