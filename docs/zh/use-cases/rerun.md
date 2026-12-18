---
outline: [2, 3]
description: 在 Olares 上为 Rerun 配置 Supabase、SMTP 和 Olares Router，通过邮箱验证码登录并检查默认聊天模型的连接。
head:
  - - meta
    - name: keywords
      content: "Olares, Rerun, Supabase, SMTP, 邮箱验证码, AI 工作区"
app_version: "0.1.25"
doc_version: "1.17"
doc_updated: "2026-12-18"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/rerun.md)为准。
:::

# 在 Olares 上安装和使用 Rerun

Rerun 为 AI 同事提供一个内置浏览器、可持久保存文件的工作区。在 Olares 上，Rerun 使用 Supabase 存储工作区数据，通过 SMTP 发送登录验证码，并调用 Olares Router 中的默认聊天模型。

## 前置条件

- 一台运行 Olares 1.12.7 或更高版本的 AMD64 设备。
- 当前 Olares 账号下已安装并运行 [Supabase](supabase.md#安装-supabase) 0.0.15 或更高版本。
- 已[配置 SMTP 发信服务](../manual/configure-smtp.md)，以便 Rerun 发送登录验证码。
- 已安装 [Olares Router](olares-router.md#选择系统默认名) 1.0.0 或更高版本，且默认聊天模型的状态为 `Callable`。

## 获取 Supabase 服务角色密钥

通过控制面板或 Olares CLI 获取并复制 Supabase 的 `SERVICE_ROLE_KEY`，安装 Rerun 时需要用到该密钥。

:::warning
服务角色密钥权限较高，请仅在安装 Rerun 时粘贴。切勿在聊天中发送密钥或分享包含密钥的截图。
:::

<tabs>
<template #控制面板>

1. 在控制面板中点击**浏览**。在你的用户名下，选择以 `supabase-` 开头的条目，例如 `supabase-laresprime`。
2. 展开**部署** > **supabase**，选择一个正在运行的 Pod。
3. 在**容器**列表中，点击 `studio` 旁的 <i class="material-symbols-outlined">terminal</i> 打开终端。
4. 运行以下命令，复制输出的完整密钥。

   ```bash
   . /runtime/keys.env && printf '%s\n' "$SERVICE_ROLE_KEY"
   ```

</template>
<template #Olares-CLI>

在 Olares 主机上运行以下命令。如果使用其他电脑，请先[安装 Olares CLI 并登录](../developer/cli-install.md)。

将每条命令中的 `laresprime` 替换为安装 Supabase 时使用的 Olares 用户名。

1. 列出 Supabase 的 Pod。

   ```bash
   olares-cli cluster pod list -n supabase-laresprime
   ```

   示例输出（仅显示前三列）：

   ```text
   NAME                        READY  STATUS
   supavisor-5c44c65ccd-ktjw7  3/3    Running
   supabase-6765755c6-q2q5k    4/4    Running
   db-6dc68d5dcd-m78rt         3/3    Running
   backend-b6544fb9c-rj79m     9/9    Running
   ```

   在 `NAME` 列中找到以 `supabase-` 开头且 `STATUS` 为 `Running` 的 Pod，复制其完整名称。本例中为 `supabase-6765755c6-q2q5k`。

2. 列出该 Pod 中的容器。将本步和下一步命令中 `/` 后面的 Pod 名称替换为刚才复制的名称。

   ```bash
   olares-cli cluster container list supabase-laresprime/supabase-6765755c6-q2q5k
   ```

   示例输出（仅显示部分列）：

   ```text
   CONTAINER             STATE
   linkerd-proxy         Running
   studio                Running
   gateway               Running
   olares-mesh-in-agent  Running
   ```

   确认 `studio` 容器正在运行。如果列表中没有 `studio`，请换一个名称以 `supabase-` 开头且正在运行的 Pod，重复此步骤。

3. 使用上一步找到的 Pod 名称，通过 `-c studio` 指定 `studio` 容器，运行以下命令查看密钥。

   ```bash
   olares-cli cluster pod exec supabase-laresprime/supabase-6765755c6-q2q5k -c studio -- sh -ec '. /runtime/keys.env && printf "%s\n" "$SERVICE_ROLE_KEY"'
   ```

   示例输出（密钥已省略部分内容）：

   ```text
   eyJhbGciOi...example...X7q9
   ```

   复制终端输出的完整密钥。如果密钥在终端中折行显示，请复制所有行，不要包含命令和终端提示符。

</template>
</tabs>

## 安装并登录 Rerun

:::info 首个工作区
Rerun 为首个工作区提供一个内置浏览器引擎。请每次使用同一个邮箱地址登录。换用其他邮箱地址可能会进入另一个没有内置引擎的工作区。
:::

1. 打开应用市场，找到 Rerun 并开始安装。
2. 将命令输出的密钥粘贴到 **SUPABASE_SECRET_KEY** 字段，完成安装。
3. 打开 Rerun，输入邮箱地址，点击 **Continue with email**。
4. 输入邮件中的六位验证码，进入 **My workspace**。

如果没有收到验证码，请先检查垃圾邮件文件夹和 [SMTP 设置](../manual/configure-smtp.md#填写系统-smtp-变量)，再重新获取验证码。

## 用简单任务测试 Rerun

1. 在 **My workspace** 中，点击右下角的紫色机器人头像，打开与 Chief of Staff 的对话。
2. 在 **Ask** 选项卡中，保留默认选项 **Default · Rerun**。使用示例会议记录测试时，发送以下消息：

   ```text
   请将会议记录整理成待办清单，列出每项任务的负责人和截止日期。

   小林将在 2027 年 1 月 12 日前汇总用户反馈，小陈将在 1 月 14 日前更新产品介绍。
   ```

   如果会议记录已保存为文本文件，点击输入框中的回形针图标，选择文件，等上传完成后只发送上面的第一句话。

3. 对照会议记录核对回复中的负责人和截止日期。在本例中，小林应在 1 月 12 日前汇总用户反馈，小陈应在 1 月 14 日前更新产品介绍。

如果没有收到回复，请打开 [Olares Router](olares-router.md#选择系统默认名)，确认 **Default models** > **Chat** 的状态为 `Callable`。

## 备份 Rerun

请管理员一并备份以下数据，并限制对备份的访问：

- Supabase 中的 Rerun 专用数据库。
- 分别存储工作区文件和浏览器数据的两个持久卷，每个容量为 8 GiB。
- 保存 Supabase 服务角色密钥的 Kubernetes Secret `rerun-installer`。

## 常见问题

### 为什么找不到 Chief of Staff 的聊天入口？

如果看板右下角没有紫色机器人头像，请确认你是否进入了首个工作区。打开 **My workspace** > **Servers**，查看当前工作区是否已分配服务器。如果只看到 **Add a server**，请向配置 Rerun 的人确认应使用哪个工作区。

### 如何查看之前的对话？

使用同一个邮箱地址登录 Rerun，打开与 Chief of Staff 的对话，点击 **Conversations**，选择要查看的对话。默认对话为 **General**。

## 了解更多

- [Rerun 官方文档](https://docs.rerun.build/)：了解如何创建 AI 同事和设置定时任务。
