---
outline: [2, 3]
description: 在 Olares 上使用 OpenMausBot 创建英语写作助手，润色英文、了解修改原因，并在不同会话中复用写作指令。
head:
  - - meta
    - name: keywords
      content: "Olares, OpenMausBot, AI 写作助手, 英文润色, 自定义指令, Olares Router"
app_version: "0.0.7"
doc_version: "1.0"
doc_updated: "2026-12-14"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/openmausbot.md)为准。
:::

# 用 OpenMausBot 创建英语写作助手

OpenMausBot 是一款开源聊天应用，你可以给每个机器人单独设置指令。创建一个英语写作助手，让它帮你润色英文、解释修改原因，再用它处理不同的写作任务。OpenMausBot 在 Olares 上默认连接 Olares Router，可以调用你在 Router 中配置的本地和云端聊天模型。

## 学习目标

- 安装 OpenMausBot 并配对浏览器。
- 创建写作助手，在不同会话中复用它的指令。
- 切换当前会话的模型，或为 OpenMausBot 设置默认模型。

## 开始之前

- 在 AMD64 节点上运行 Olares 1.12.7 或更高版本。本教程适用于 OpenMausBot Chart 0.0.7，对应的 OpenMausBot 版本为 0.1.200。
- [在 Olares Router 中设置默认聊天模型](./olares-router.md#选择系统默认名)，等待模型状态显示为可调用（**Callable**）。

Olares 上的 OpenMausBot 支持文字聊天。本地 Shell 命令、通过命令启动的 MCP 工具和浏览器控制均已禁用。

## 安装 OpenMausBot

1. 打开应用市场，搜索 `OpenMausBot`。
2. 安装 OpenMausBot，等待安装完成。

## 配对浏览器

从 Launchpad 打开 OpenMausBot。点击应用窗口右上角关闭按钮旁带向外箭头的方框图标，在单独的浏览器窗口中打开配对页面。如果 Olares 桌面内的应用窗口显示 `refused to connect`，也可以通过这个图标打开配对页面。

如果管理员已经给了你配对码，直接前往[连接浏览器](#连接浏览器)。

### 生成配对码

生成配对码需要管理员权限。先[安装 Olares CLI](../developer/cli-install.md#安装-olares-cli-和-agent-skills)，再[登录安装了 OpenMausBot 的 Olares 实例](../developer/cli-install.md#登录-olares)。

1. 打开[控制面板](../manual/olares/controlhub/index.md)，在左侧栏点击 **Namespace**，搜索 `openmausbot`，复制该实例的命名空间名称。
2. 在左侧栏点击 **Pods**。在 **Pod list** 标签页中筛选 **Running** 状态，搜索 `openmausbot`，复制该实例的完整 Pod 名称。
3. 将 `<namespace>` 和 `<pod>` 替换为刚复制的名称，去掉尖括号，然后在终端运行命令。

   ```bash
   olares-cli cluster pod exec <namespace>/<pod> -c openmausbot -- node /app/dist-server/openmausbot.js pair --label "Browser" --ttl 5m
   ```

4. 复制配对码。配对码五分钟后过期，过期后可以重新运行命令生成新的配对码。

### 连接浏览器

回到独立浏览器窗口中的 OpenMausBot 配对页面，输入配对码和一个容易辨认的设备名称，然后点击 **Connect**。进入聊天界面后，就可以创建第一个机器人。

## 创建写作助手

1. 点击左侧栏顶部的 **+**，创建一个机器人。
2. 点击会话顶部的机器人头像，打开详情面板。在面板中点击设置图标，选择 **Instructions**。
3. 输入下面的指令，在 **Job** 字段填入 `English Writing Assistant`，然后点击 **Done**。

   > 你是我的英语写作助手。请润色我的英文，保留原意和语气。先给出修改后的英文，再用中文简要解释主要改动。措辞要自然，并适合目标读者。

## 在不同会话中使用写作助手

### 润色一句英文

把下面这句话发给写作助手。

> I am looking forward to hear from you and hope we can have a further discuss about this project.

助手会先给出润色后的句子，再简要解释主要改动。润色结果可能是：

> I look forward to hearing from you, and I hope we can discuss this project further.

### 继续已有会话

1. 在左侧栏选中写作助手，点击会话顶部的机器人头像，再到 **Activity** > **Threads** 中选中刚才的会话。
2. 发送下面这条消息：

   > 能把上一句改得更口语一点吗？像是写给一位熟悉的同事。

### 新建会话

1. 在机器人的详情面板中，点击 **Activity** 下 **Threads** 旁边的 **+**。
2. 直接发送下面这句话。

   > She suggested me to apply for this position because I have many experiences in marketing.

每条会话各自保存聊天记录，同时沿用写作助手的指令。在新会话里，助手也会给出润色后的英文并解释主要改动。

## 配置聊天模型

OpenMausBot 默认通过内置的 Router 连接调用 `default-chat`。根据想调整的范围，选择对应的入口。

| 想调整什么 | 在哪里改 | 影响范围 |
| --- | --- | --- |
| 当前会话使用的模型 | OpenMausBot 会话右上角的模型选择器 | 当前会话 |
| OpenMausBot 的默认模型 | OpenMausBot 应用设置中的 `MODEL_ID` | 当前安装的 OpenMausBot 实例 |
| `default-chat` 指向的模型 | Olares Router 的默认模型页面 | 通过 Router 调用 `default-chat` 的应用 |

### 切换当前会话的模型

打开会话右上角的模型选择器，选择聊天模型，然后发一条消息测试。

### 为 OpenMausBot 设置默认模型

1. [从 Router 复制完整模型名称](./olares-router.md#从-router-获取连接信息)，也可以使用已在 Router 中配置的别名。
2. 前往**设置** > **应用** > **OpenMausBot**，点击**管理环境变量**。将 `MODEL_ID` 改为模型名或别名，保持 `MODEL_ENTRANCE` 和 `MODEL_KEY` 为空，依次点击**确认**和**应用**。
3. 等待应用重启后，在独立浏览器窗口中重新打开 OpenMausBot。创建一个测试机器人，查看首个会话显示的模型，再发一条消息测试。

如果想让 OpenMausBot 重新跟随 Router 的默认模型，将 `MODEL_ID` 改回 `default-chat`，然后点击**应用**。

### 更改 `default-chat` 指向的模型

在 Olares Router 中[更改默认聊天模型](./olares-router.md#选择系统默认名)，等待聊天（**Chat**）这一行显示为可调用（**Callable**）。之后，OpenMausBot 通过 Router 发给 `default-chat` 的请求会使用新选定的模型。

### 连接其他模型端点

如果要连接同一 Olares 域名下的其他 OpenAI 兼容服务，先在目标服务中找到完整模型 ID，再从该应用的设置中找到 API 入口。请选择能直接接收 API 请求的入口。如果入口会跳转到浏览器登录页，OpenMausBot 将无法通过它调用模型。

打开 OpenMausBot 的[应用环境变量](../manual/olares/settings/manage-app-env.md#编辑应用专属变量)，填写以下字段。

| 字段 | 填写内容 |
| --- | --- |
| `MODEL_ID` | 目标服务显示的完整模型 ID。 |
| `MODEL_ENTRANCE` | 入口主机名的第一段。例如，入口为 `https://abc123.alice.olares.com` 时，填写 `abc123`。 |
| `MODEL_KEY` | 如果入口要求 Bearer 认证，填写该服务的 API 密钥。否则留空。 |

确认改动后，点击**应用**。等待应用重启，再在独立浏览器窗口中打开 OpenMausBot，用配置好的模型发送一条测试消息。

## 了解更多

- [使用 Olares Router 作为 AI 网关](./olares-router.md)，配置本地和云端模型。
- [在 Olares 上部署本地大模型](./llm-base-apps.md)。
