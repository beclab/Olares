---
outline: [2, 3]
description: 在 Olares 上使用 OpenMausBot 创建英文写作和翻译助手，在不同会话中复用指令，并为不同任务选择合适的聊天模型。
head:
  - - meta
    - name: keywords
      content: "Olares, OpenMausBot, AI 助手, 自定义指令, 英文写作助手, 翻译助手, Olares Router"
app_version: "0.0.8"
doc_version: "1.0"
doc_updated: "2026-12-16"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/openmausbot.md)为准。
:::

# 使用 OpenMausBot 为不同任务创建 AI 助手

OpenMausBot 是一款开源聊天应用，支持创建多个机器人（Bot），为每个机器人单独设置指令和模型。例如，你可以创建一个写作助手来润色英文，再创建一个翻译助手将英文翻译成中文。切换助手或开始新会话时，无需重复输入相同的指令。

OpenMausBot 默认连接 Olares Router。

## 学习目标

- 安装 OpenMausBot 并配对浏览器。
- 为不同任务创建具有自定义指令的机器人。
- 在不同会话中复用机器人的指令。
- 为单个机器人和会话选择聊天模型。

## 准备工作

- 在 AMD64（x86-64）节点上运行 Olares 1.12.7 或更高版本。应用市场中的 OpenMausBot 仅支持 AMD64 架构。
- [在 Olares Router 中设置默认聊天模型](./olares-router.md#选择系统默认名)，等待 **Chat** 行的状态显示为 **Callable**（可调用）。

:::info Olares 上支持的功能
Olares 版 OpenMausBot 支持文字聊天。本地 Shell 命令、通过命令启动的 MCP 工具和浏览器控制均已禁用。
:::

## 安装 OpenMausBot

1. 打开应用市场，搜索“OpenMausBot”。
2. 保留默认模型设置，安装 OpenMausBot 并等待安装完成。

新建的机器人使用 `default-chat`，由 Router 将请求发送至当前设置的默认聊天模型。

## 配对浏览器

从启动台 打开 OpenMausBot。首次连接浏览器时，你需要使用临时配对码完成配对。

:::tip
如果 Olares 桌面中的应用窗口显示 `refused to connect`，点击窗口右上角关闭按钮旁带向外箭头的方框图标，在单独的浏览器窗口中打开 OpenMausBot。
:::

### 生成配对码

生成配对码需要 Olares 管理员权限。

1. 确保你的电脑上已[安装 Olares CLI](../developer/cli-install.md#安装-olares-cli-和-agent-skills)。
2. 使用管理员账号[登录安装了 OpenMausBot 的 Olares 实例](../developer/cli-install.md#登录-olares)。
3. 打开[控制面板（Control Hub）](../manual/olares/controlhub/index.md)，点击左侧栏的 **Namespace**。
4. 搜索 `openmausbot`，复制目标 OpenMausBot 实例的命名空间名称。
5. 点击左侧栏的 **Pods**。在 **Pod list** 页签中，将状态筛选为 **Running**，然后搜索 `openmausbot`。
6. 复制步骤 4 中对应命名空间下正在运行的 Pod 的完整名称。
7. 将以下命令中的 `<namespace>` 和 `<pod>` 替换为刚才复制的名称，去掉尖括号，然后在终端中执行命令。

   ```bash
   olares-cli cluster pod exec <namespace>/<pod> -c openmausbot -- node /app/dist-server/openmausbot.js pair --label "Browser" --ttl 5m
   ```

8. 从命令输出中复制配对码。配对码的有效期为五分钟。如需新的配对码，请重新执行命令。

:::info 为成员配对浏览器
如果你需要帮助成员配对浏览器，请为该成员的 OpenMausBot 实例生成配对码，并将配对码提供给该成员。成员随后即可按照下方的步骤[连接浏览器](#连接浏览器)。
:::

### 连接浏览器

1. 在 OpenMausBot 配对页面输入配对码，并填写一个便于识别的设备名称。
2. 点击 **Connect**。

进入聊天工作区后，你就可以创建第一个机器人了。

## 创建具有自定义指令的机器人

创建一个英文写作助手，让它帮你润色英文并解释修改原因。

1. 点击左侧栏顶部的 **+** 创建机器人。
2. 点击会话顶部的机器人图标，打开详情面板。点击面板顶部的设置图标，选择 **Instructions**。
3. 输入以下指令：

   ```text
   You are my English writing assistant. Polish my writing while keeping my meaning and tone. Give me the revised text first, then briefly explain the main changes. Use natural English that suits the intended audience.
   ```

4. 将 **Job** 设置为 `English Writing Assistant`，然后点击 **Done**。

## 使用写作助手

写作助手会在每个会话（Thread）中使用已保存的指令。每个会话拥有独立的对话历史。

### 润色句子

向写作助手发送以下句子：

> I am looking forward to hear from you and hope we can have a further discuss about this project.

写作助手会先给出润色后的句子，再简要解释修改原因。润色结果可能如下：

> I look forward to hearing from you, and I hope we can discuss this project further.

### 继续同一会话

在刚才润色句子的会话中继续提问。如需重新打开该会话，请在机器人详情面板中进入 **Activity** > **Threads**，选择原来的会话。

> Could you make the previous sentence sound more casual, as if I were writing to a colleague I know well?

写作助手可以结合之前的聊天内容调整语气。例如：

> Looking forward to hearing from you! I'd love to chat more about this project.

### 在新会话中复用机器人指令

1. 打开对话顶部的会话选择器，选择 **New thread**。
2. 直接发送以下句子，无需附加任何指令：

   > She suggested me to apply for this position because I have many experiences in marketing.

写作助手仍会按照之前保存的指令润色句子，并解释修改原因。润色结果可能如下：

> She suggested that I apply for this position because I have extensive experience in marketing.

## 为其他任务创建第二个机器人

如果你还需要将英文翻译成中文，可以单独创建一个翻译助手，保留写作助手原有的指令。

1. 点击左侧栏顶部的 **+** 创建另一个机器人。
2. 打开机器人的 **Instructions**，输入以下指令：

   ```text
   Translate English text into natural Chinese while preserving the original meaning and tone. Return only the translation, without explanations.
   ```

3. 将 **Job** 设置为 `English-to-Chinese Translator`，然后点击 **Done**。
4. 发送刚才在写作助手新会话中使用的同一个句子：

   > She suggested me to apply for this position because I have many experiences in marketing.

翻译助手应只返回中文译文。例如：

> 她建议我申请这个职位，因为我有丰富的市场营销经验。

现在，你可以在左侧栏切换这两个机器人。每个机器人都保留各自的指令，切换写作和翻译任务时无需重新配置。

## 使用其他聊天模型（可选）

默认情况下，新建的机器人使用 `default-chat`，该名称指向 Olares Router 中设置的默认聊天模型。

你可以为机器人或单个会话选择其他聊天模型。切换模型前，请进入 Olares Router 的 **LLM** 页面，确保目标模型的 **Type**（类型）为 **chat**，且 **Status**（状态）为 **Callable**（可调用）。

- **为机器人选择模型**：点击对话顶部的机器人图标，打开机器人设置，选择 **Model**，然后选择一个聊天模型。新建的会话默认使用该机器人所选的模型。
- **为单个会话选择模型**：打开对话区域右上角的模型选择器，选择一个聊天模型。如需恢复使用机器人设置的模型，选择 **Use [bot name]'s model**。

有关模型配置的更多信息，请参阅[使用 Olares Router 作为你的 AI 网关](./olares-router.md)。

## 了解更多

- [使用 Olares Router 作为你的 AI 网关](./olares-router.md)：了解 Router 如何处理模型命名和身份验证。
- [在 Olares 上运行本地大语言模型](./llm-base-apps.md)：部署本地聊天模型。
