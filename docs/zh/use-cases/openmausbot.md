---
outline: [2, 3]
description: 把 OpenMausBot 接到 Olares 上的对话模型，在同一条会话中记录一批货物的数量、预留和发货情况。
head:
  - - meta
    - name: keywords
      content: "Olares, OpenMausBot, 本地模型, 机器人对话, 任务记录"
app_version: "0.0.7"
doc_version: "1.0"
doc_updated: "2026-12-10"
---

:::warning
本文档由 AI 翻译。如涉及关键操作，请以[英文原文](../../use-cases/openmausbot.md)为准。
:::

# 用 OpenMausBot 跟进一个批次的发货记录

备货时，可以把批次号、初始数量和每次预留记录在同一条机器人会话中。下次发货时，重新打开这条会话，直接告诉机器人本次发出了多少件，它就能接着之前的记录计算余量。

## 学习目标

- 使用 Router 的 `default-chat` 开始对话。
- 配对浏览器，并为一个批次建立独立会话。
- 从历史记录中打开原会话，继续更新数量。

## 开始之前

准备一台运行 Olares 1.12.7 或更高版本的 AMD64 节点。使用默认连接前，请确认 Olares Router 的 `default-chat` 路由已有可用模型。管理员可在 Router 中查看，或运行 `olares-cli router route list --kind default`。

本教程适用于测试市场的 OpenMausBot Chart 0.0.7，对应应用版本 0.1.200。如果你的市场源里没有这个版本，请向管理员获取。这个版本支持文本对话，本地 Shell、命令型 MCP 工具和浏览器控制均已禁用。

## 使用默认设置安装

1. 在应用市场打开 **OpenMausBot**，点击**安装**，保留默认的模型设置。应用会自动连接 Olares Router 的共享入口（`http://3a77b15d.shared.olares.com/v1`），使用 `default-chat` 路由，无需手填入口、模型 ID 或密钥。
2. 从启动台打开 OpenMausBot。如果页面提示登录，请先登录 Olares。

## 配对浏览器

首次访问时，页面会要求输入配对码和设备名称。普通使用者可以向该应用的管理员索取短期有效的配对码。

管理员可以在已通过 `olares-cli` 登录同一 Olares 账号的电脑上执行以下命令。在[控制面板](../manual/olares/controlhub/manage-workload.md)中找到 OpenMausBot 工作负载，将其命名空间填入 `<namespace>`。将第一条命令列出的运行中 Pod 名称填入 `<pod>`。

```sh
olares-cli cluster pod list -n <namespace>
olares-cli cluster pod exec <namespace>/<pod> -c openmausbot -- node /app/dist-server/openmausbot.js pair --label "Browser" --ttl 5m
```

在配对页输入配对码，为浏览器起一个容易辨认的名称，然后点击**连接**。配对成功后即可看到机器人列表。

## 重新打开批次会话，更新余量

1. 在侧栏新建一个机器人，保留默认模型。新机器人会继承 `default-chat`。为本批货物新建对话，发送第一条记录：

   > 批次 P-17 有 12 箱货，每箱 4 件。请记下批次号和初始数量。

2. 确认回复中有 `P-17` 和 **48 件**。在同一条会话中继续发送：

   > 为到店自提预留 6 件。还有多少件可用？

3. 机器人应回复 **42 件**。关闭页面，下次打开 OpenMausBot 时选择同一个机器人，再从对话历史中打开该批次。确认之前的两条记录都在。
4. 直接发送本次的发货数量，无需重述批次号和上次余量：

   > 今天又从可用库存中发出了 5 件。批次号是什么？还有多少件可用？

   将回复与发货记录核对。这个批次是 **P-17**，可用余量应为 **37 件**。下一个批次另开一条会话，便于分别跟进。

## 可选：指定其他模型

在 Olares 应用设置中修改 OpenMausBot 的以下参数。只改本应用的模型 ID，不会影响其他应用使用的 Router 默认路由。

| 字段 | 默认值 | 何时修改 |
| --- | --- | --- |
| `MODEL_ID` | `default-chat` | 使用其他 Router 模型时，填写 Router 中的完整模型 ID 或别名。直连模型服务时，填写该服务实际提供的模型 ID。 |
| `MODEL_ENTRANCE` | 留空，使用共享 Router | 直连同一 Olares 域下的其他兼容 OpenAI 的服务时，填入口域名的第一段。例如 `https://abc123.alice.olares.com` 只填 `abc123`。 |
| `MODEL_KEY` | 留空 | 仅当直连的 HTTPS 入口要求 Bearer 密钥时填写。如果端点将 API 请求重定向到网页登录页，机器人将无法调用它。 |
