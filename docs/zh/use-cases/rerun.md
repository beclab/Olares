---
outline: [2, 3]
description: 在 Olares 上配置 Supabase、邮件服务和默认聊天模型，安装 Rerun，通过邮箱验证码登录工作区，发送消息并上传附件。
head:
  - - meta
    - name: keywords
      content: "Olares, Rerun, Supabase, SMTP, 邮箱验证码, AI 工作区"
app_version: "0.1.24"
doc_version: "1.15"
doc_updated: "2026-12-16"
---

# 在 Olares 上安装和使用 Rerun

Rerun 为 AI 同事提供带有内置浏览器的工作区。你可以通过对话分配任务、上传文件，并在应用重启后继续之前的工作。

本文以整理会议记录为例，介绍如何在 Olares 上安装 Rerun，通过邮箱验证码登录工作区，并让 AI 同事从会议记录中提取待办事项。

## 学习目标

- 配置 Supabase、SMTP 和默认聊天模型，并安装 Rerun。
- 使用邮箱验证码登录工作区，让 AI 同事将对话中输入或上传的会议记录整理成待办清单。
- 重启 Rerun 后，查看之前的对话和文件。

## 开始前

准备一台采用 `amd64` 架构、运行 Olares 1.12.7 或更高版本的设备。请使用同一个 Olares 账号完成以下配置并安装 Rerun。

### 准备 Supabase

Rerun 使用 Supabase 存储工作区数据。如果同一 Olares 账号下的其他应用已经在使用本机的 Supabase 0.0.15 或更高版本，可以直接复用该实例。

如果尚未安装 Supabase，请从**应用市场**安装。如果版本低于 0.0.15，请先更新。继续之前，确认 Supabase 正在运行。

### 配置邮件服务

Rerun 通过当前账号的 SMTP 服务发送登录验证码。前往**设置** > **高级** > **系统环境变量**，参照[配置 SMTP](https://www.olares.com/docs/zh/use-cases/karakeep#配置-smtp-以发送邮件邀请)中的环境变量说明，填写 SMTP 服务器地址和发件人邮箱地址。根据邮件服务商的要求配置端口、加密协议、用户名和授权凭据。

### 设置默认聊天模型

Rerun 通过 Olares Router 的 `default-chat` 路由调用聊天模型，无需另行配置 OpenRouter API 密钥。

1. 打开 Olares Router（1.0.0 或更高版本），进入 **Default models**。
2. 为 **Chat** 选择聊天模型，确认状态显示为 **Callable**。

如果 **Chat** 下没有可选的模型，请先确认已有可用的聊天模型。有关默认模型的设置，请参阅 [**Olares Router 使用指南**](https://www.olares.com/docs/zh/use-cases/olares-router)。

## 获取 Supabase 服务角色密钥

安装 Rerun 时，需要将 Supabase 的 `SERVICE_ROLE_KEY` 填入 `SUPABASE_SECRET_KEY`。任选以下一种方式获取密钥。两种方式都以 Olares 用户名 `laresprime` 为例，对应的命名空间为 `supabase-laresprime`。

:::warning
服务角色密钥权限较高。请勿将密钥粘贴到对话中，也不要分享包含密钥的终端截图。
:::

### 通过控制面板获取

1. 打开 **控制面板**（Control Hub），点击**浏览**，选择安装 Supabase 的账号对应的命名空间，例如 `supabase-laresprime`。
2. 在**部署**下展开 `supabase`，选择名称以 `supabase-` 开头且正在运行的 Pod。
3. 在**容器**列表中，点击 `studio` 旁的终端图标。
4. 在终端中运行以下命令，复制输出的密钥。

   ```sh
   . /runtime/keys.env && printf '%s\n' "$SERVICE_ROLE_KEY"
   ```

### 通过 Olares CLI 获取

Olares 主机自带 CLI，路径为 `/usr/local/bin/olares-cli`。如果在其他电脑上操作，请先[安装 Olares CLI 并登录](https://www.olares.com/docs/zh/developer/cli-install)。

1. 将命令中的 `laresprime` 替换为安装 Supabase 的 Olares 用户名，列出该命名空间下的 Pod。

   ```sh
   olares-cli cluster pod list -n supabase-laresprime
   ```

2. 找到名称以 `supabase-` 开头且正在运行的 Pod，复制完整的 Pod 名称。
3. 将下方命令中的 `laresprime` 替换为同一用户名，将 `POD_NAME` 替换为刚才复制的 Pod 名称。运行命令，查看该 Pod 中的容器。

   ```sh
   olares-cli cluster container list supabase-laresprime/POD_NAME
   ```

4. 确认列表中有 `studio` 容器。如果没有，请检查其他以 `supabase-` 开头的运行中 Pod。
5. 在下方命令中替换 `laresprime` 和 `POD_NAME`，使用包含 `studio` 容器的 Pod 名称。运行命令，复制输出的密钥。

   ```sh
   olares-cli cluster pod exec supabase-laresprime/POD_NAME -c studio -- sh -ec '. /runtime/keys.env && printf "%s\n" "$SERVICE_ROLE_KEY"'
   ```

## 安装并登录 Rerun

1. 在**应用市场**中搜索 Rerun，打开应用详情页，点击**安装**。
2. 将刚才复制的密钥粘贴到 `SUPABASE_SECRET_KEY` 字段，完成安装。
3. 等待应用状态变为**运行中**，然后打开 Rerun。
4. 输入邮箱地址，点击 **Continue with email**，保留当前登录页面。
5. 打开邮箱，查看 Rerun 发来的六位验证码。回到刚才的登录页面，输入验证码。

如果没有收到验证码，请先检查垃圾邮件文件夹，再核对当前 Olares 账号的 SMTP 设置。

## 基础使用

登录后，Rerun 会自动打开 **My workspace**。你可以在右侧的**提问**面板中与 AI 同事对话。

### 发送第一条消息

保留默认选项，在输入框中描述你的任务并发送。例如，你可以请 AI 同事整理以下会议记录。

```text
请把这段会议记录整理成待办清单，列出每项任务的负责人和截止时间。

小林周三前整理用户反馈，小陈周五前更新产品介绍。下次会议的时间还没定。
```

回复中的待办清单应列出小林和小陈各自的任务和截止时间。你还可以在同一对话中追问“还有哪些事项需要确认？”

如果没有收到回复，请打开 Olares Router，检查 **Default models** 中 **Chat** 的状态是否为 **Callable**。

### 上传附件

如果会议记录已保存在文件中，可以直接上传。

1. 在右侧的**提问**面板中，将保存会议记录的文本文件添加为附件。
2. 输入“请将附件中的会议记录整理成待办清单，列出每项任务的负责人和截止时间”，然后发送消息。
3. 在对话中查看刚上传的附件和 AI 同事整理的待办清单。

## 检查重启后的工作区

等当前任务完成后，在**应用市场**中暂停 Rerun，再重新启动。应用恢复运行后，从 Olares 桌面打开 Rerun。

- 如果仍处于登录状态，可以直接返回原工作区。
- 如果出现登录页面，请使用上次的邮箱地址登录。

聊天记录和文件仍然可用。

## 存储和备份

Rerun 在 Supabase 中使用独立的数据库。工作区文件和浏览器引擎数据分别保存在两个持久卷中，每个持久卷的容量为 8 GiB。

安装时提供的 Supabase 服务角色密钥保存在 Kubernetes Secret `rerun-installer` 中。每次重建 Web Pod 时，只有数据库初始化容器会读取该密钥。日常运行时，Rerun 使用自己的专用凭据。

建议一并备份以下数据，并限制对备份的访问。

- Supabase 中的 Rerun 专用数据库
- 保存工作区文件和浏览器引擎数据的两个持久卷
- 保存安装密钥的 Kubernetes Secret `rerun-installer`

## 了解更多

- [**设置系统级环境变量**](https://www.olares.com/docs/zh/manual/manage-system-env)：查看和修改 Rerun 发送登录验证码所需的 SMTP 配置。
- [**在控制面板中管理工作负载**](https://www.olares.com/docs/zh/manual/olares/controlhub/manage-workload)：了解如何查找应用的命名空间、工作负载和容器组。
- [**Rerun 官方文档**](https://docs.rerun.build/)：了解如何创建 AI 同事、使用浏览器执行任务和设置定时任务等进阶功能。
