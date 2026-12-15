---
outline: [2, 3]
description: 在 Olares 上使用 OpenMausBot 创建英文写作和翻译助手，在不同会话中复用指令，并为不同任务选择合适的聊天模型。
head:
  - - meta
    - name: keywords
      content: "Olares, OpenMausBot, AI 助手, 自定义指令, 英文写作助手, 翻译助手, Olares Router"
app_version: "0.0.8"
doc_version: "1.0"
doc_updated: "2026-12-15"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/openmausbot.md)为准。
:::

# 使用 OpenMausBot 为不同任务创建 AI 助手

OpenMausBot 是一款开源聊天应用，你可以创建多个机器人，为每个机器人单独设置指令和模型。例如，你可以创建一个写作助手来润色英文，再创建一个翻译助手将英文翻译成中文。切换助手或开始新会话时，无需重复输入相同的指令。

在 Olares 上，OpenMausBot 默认连接 Olares Router，可以调用你在 Router 中配置的本地和云端聊天模型。

## 学习目标

- 安装 OpenMausBot 并配对浏览器。
- 为不同任务创建具有自定义指令的机器人。
- 在不同会话中复用机器人的指令。
- 为单个机器人、会话或应用配置聊天模型。

## 准备工作

- 在 AMD64（x86-64）节点上运行 Olares 1.12.7 或更高版本。应用市场中的 OpenMausBot 仅支持 AMD64 架构。
- [在 Olares Router 中设置默认聊天模型](./olares-router.md#选择系统默认名)，等待 **Chat** 行的状态显示为 **Callable**（可调用）。

:::info Olares 上支持的功能
Olares 版 OpenMausBot 支持文字聊天。本地 Shell 命令、通过命令启动的 MCP 工具和浏览器控制均已禁用。
:::

## 安装 OpenMausBot

1. 打开应用市场，搜索“OpenMausBot”。
2. 安装 OpenMausBot，等待安装完成。

## 配对浏览器

从 Launchpad 打开 OpenMausBot。首次连接浏览器时，你需要使用临时配对码完成配对。

:::tip
如果 Olares 桌面中的应用窗口显示 `refused to connect`，点击窗口右上角关闭按钮旁带向外箭头的方框图标，在单独的浏览器窗口中打开 OpenMausBot。
:::

生成配对码需要 Olares 管理员权限。你可以向管理员获取有效的配对码。

如果你已有配对码，直接前往[连接浏览器](#连接浏览器)。

### 生成配对码

先[安装 Olares CLI](../developer/cli-install.md#安装-olares-cli-和-agent-skills)，再[登录安装了 OpenMausBot 的 Olares 实例](../developer/cli-install.md#登录-olares)。

1. 打开[控制面板](../manual/olares/controlhub/index.md)，点击左侧栏的 **Namespace**。
2. 搜索 `openmausbot`，复制对应实例的命名空间名称。
3. 点击左侧栏的 **Pods**。在 **Pod list** 标签页中，筛选 **Running** 状态并搜索 `openmausbot`。
4. 复制对应实例的完整 Pod 名称。
5. 将 `<namespace>` 和 `<pod>` 替换为刚复制的名称，去掉尖括号，然后在终端运行以下命令：

   ```bash
   olares-cli cluster pod exec <namespace>/<pod> -c openmausbot -- node /app/dist-server/openmausbot.js pair --label "Browser" --ttl 5m
   ```

6. 从命令输出中复制配对码。

配对码的有效期为五分钟。如果配对码已过期，重新运行命令即可生成新的配对码。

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

## 在不同会话中复用机器人指令

每个机器人都可以有多个会话（Thread）。各个会话拥有独立的聊天记录，并使用该机器人保存的指令。

### 润色句子

向写作助手发送以下句子：

> I am looking forward to hear from you and hope we can have a further discuss about this project.

写作助手会先给出润色后的句子，再简要解释修改原因。润色结果可能如下：

> I look forward to hearing from you, and I hope we can discuss this project further.

### 继续之前的会话

1. 打开会话顶部的会话选择器，选择之前的会话。
2. 发送以下消息：

   > Could you make the previous sentence sound more casual, as if I were writing to a colleague I know well?

写作助手可以结合之前的聊天内容调整语气。例如：

> Looking forward to hearing from you! I'd love to chat more about this project.

### 开始新会话

1. 打开会话顶部的会话选择器，选择 **New thread**。
2. 直接发送以下句子，无需附加任何指令：

   > She suggested me to apply for this position because I have many experiences in marketing.

写作助手仍会按照之前保存的指令润色句子，并解释修改原因。润色结果可能如下：

> She suggested that I apply for this position because I have extensive experience in marketing.

你也可以在机器人详情面板的 **Activity** > **Threads** 下切换已有会话或开始新会话。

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

## 配置聊天模型

OpenMausBot 默认连接 Olares Router，并使用 `default-chat`。你可以为不同的机器人或会话选择模型，也可以更改新建机器人的初始模型。

| 层级 | 配置位置 | 生效范围 |
| --- | --- | --- |
| Router | Olares Router 中的 **Default models** | 所有使用 `default-chat` 的应用实际调用的模型。 |
| 应用（Application） | OpenMausBot 应用设置中的 `MODEL_ID` | 新建机器人的初始模型。 |
| 机器人（Bot） | **Bot settings** > **Model** | 该机器人新建会话时使用的默认模型。 |
| 会话（Thread） | 会话中的模型选择器 | 仅当前会话使用的模型。 |

### 为机器人选择模型

你可以根据任务需要，为写作助手和翻译助手分别选择不同的聊天模型。

1. 在左侧栏选择机器人，点击会话顶部的机器人图标。
2. 在详情面板中点击设置图标，选择 **Model**。
3. 打开模型选择器，选择聊天模型。
4. 开始新会话并发送测试消息。

新会话默认使用该机器人选定的模型。更改此设置不会影响其他机器人，也不会覆盖已有会话中单独选择的模型。

### 为会话选择模型

1. 打开已有会话或开始新会话。
2. 打开会话右上角的模型选择器，选择其他聊天模型。
3. 发送消息，测试所选模型。

此设置仅对当前会话生效，不会影响其他会话或机器人的模型设置。

如需恢复使用机器人的模型，打开模型选择器，选择 **Use [bot name]'s model**。其中，`[bot name]` 为机器人的名称。

### 设置新建机器人的初始模型

如需将 Router 中的指定模型设为新建机器人的初始模型，请在 OpenMausBot 应用设置中配置 `MODEL_ID`。此设置不会更改 Router 的默认聊天模型。

1. [从 Router 复制完整模型名称](./olares-router.md#从-router-获取连接信息)，或使用已在 Router 中配置的别名。
2. 前往**设置** > **应用** > **OpenMausBot**，点击**管理环境变量**。
3. 将 `MODEL_ID` 设置为模型名称或别名。将 `MODEL_ENTRANCE` 和 `MODEL_KEY` 留空。
4. 点击**确认**，然后点击**应用**。
5. 等待应用重启后，重新打开 OpenMausBot。
6. 创建一个机器人，在会话中检查其初始模型并发送测试消息。

如需让新建的机器人重新使用 Router 的默认聊天模型，将 `MODEL_ID` 设置为 `default-chat` 并应用更改。

### 更改 default-chat 对应的模型

如需更改所有依赖 `default-chat` 的应用所使用的模型，请[在 Olares Router 中更改默认聊天模型](./olares-router.md#选择系统默认名)，等待 **Chat** 行的状态显示为 **Callable**（可调用）。

此后，OpenMausBot 通过 `default-chat` 发送给 Router 的请求将使用新选择的模型。

### 连接其他模型端点

你也可以通过 HTTPS 将 OpenMausBot 直接连接到同一 Olares 域内其他兼容 OpenAI API 的模型服务。

从目标服务获取准确的模型 ID，并在目标应用的设置中找到 API 入口。该入口必须能够直接接收 API 请求，不能重定向至浏览器登录页面。

1. 打开 OpenMausBot 的[应用环境变量设置](../manual/olares/settings/manage-app-env.md#编辑应用专属变量)。
2. 配置以下变量：

   | 变量 | 值 |
   | --- | --- |
   | `MODEL_ID` | 目标服务提供的准确模型 ID。 |
   | `MODEL_ENTRANCE` | 入口主机名的第一部分。例如，对于 `https://abc123.alice.olares.com`，填写 `abc123`。 |
   | `MODEL_KEY` | 如果入口需要 Bearer 身份验证，填写 API 密钥，否则留空。 |

3. 点击**确认**，然后点击**应用**。
4. 等待应用重启后，重新打开 OpenMausBot。
5. 创建一个测试机器人，使用配置的模型发送消息。

## 了解更多

- [使用 Olares Router 作为你的 AI 网关](./olares-router.md)，配置本地和云端模型。
- [在 Olares 上运行本地大语言模型](./llm-base-apps.md)，部署本地聊天模型。
