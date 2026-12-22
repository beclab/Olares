---
outline: [2, 3]
description: 在 Olares 上配置 Mautic 管理员账号、邮件发送和公开访问链接，并通过可选的 MCP 连接让 Lares 读取数据、准备邮件草稿。
head:
  - - meta
    - name: keywords
      content: "Olares, Mautic, 邮件营销, 营销自动化, SMTP, 密码重置, Lares, MCP"
app_version: "0.0.11"
doc_version: "1.0"
doc_updated: "2026-12-18"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/mautic.md)为准。
:::

# 使用 Mautic 配置邮件营销

Mautic 可以收集联系人、按条件划分受众，并通过自动化营销活动发送邮件。在 Olares 上，你可以使用系统 SMTP 配置发信，也可以连接 Lares，查看联系人列表和邮件统计，或准备邮件草稿。

## 前提条件

- Olares 1.12.7 或更高版本。

## 安装并登录

1. 安装 Mautic 前，打开 Olares **设置** > **高级** > **管理系统环境变量**。将 `OLARES_USER_EMAIL` 设为你能收信的邮箱，依次点击**确认**和**应用**。Mautic 会用这个地址初始化管理员账号的邮箱。操作方法见[管理系统环境变量](../manual/manage-system-env.md)。
2. 打开 Market，搜索 Mautic，点击**获取**。设置 **ADMIN_PASSWORD**，点击**安装**，等待安装完成。建议使用密码管理器生成至少 16 位的随机密码，并避免与其他账号共用。

   :::tip 安装时就选择强密码
   安装字段接受至少 8 位的密码，但 Mautic 登录时还会检查密码强度。容易猜测的密码可能通过安装校验，却在首次登录时触发密码重置。
   :::

3. 从启动台打开 Mautic，使用用户名 `admin` 和安装时设置的密码登录。
4. 点击右上角的 **Profile**，选择 **Account**。在 **Account Details** 下检查 **Email**。如需修改，填写可正常收信的邮箱后点击 **Save**。

安装密码和 `OLARES_USER_EMAIL` 只在首次初始化账号时使用。要修改已有账号的邮箱或密码，请在 Mautic 的 **Profile** > **Account** 中操作。修改安装环境变量不会更新已有账号。

## 配置邮件发送

启用 Olares SMTP 后，Mautic 默认使用这组配置发信。SMTP 账号负责发信，Mautic 账号中的邮箱负责接收密码重置和配置测试邮件，两者可以不同。

### 使用 Olares SMTP

按照[配置 SMTP 发信](../manual/configure-smtp.md)完成设置。启用 SMTP 后，Mautic 会自动使用系统配置。

### 为 Mautic 单独配置邮件服务

1. 在 Mautic 中打开 **Settings** > **Configuration** > **Email Settings**。根据服务商提供的参数配置 **Email DSN**，按照 [Mautic SMTP 配置说明](https://docs.mautic.org/en/7.2/configuration/settings.html#smtp-transport)填写协议、服务器、端口、用户名、密码和选项。
2. 将 **E-mail address to send mail from** 设为服务商允许使用的发件地址，点击 **Save**。
3. 点击 **Send test email**，检查 Mautic 账号邮箱的收件箱。测试使用的是已保存的配置。

:::info 配置优先级
在 Mautic 内保存的邮件传输配置优先于 Olares SMTP。如果修改 Olares 变量后没有效果，检查 Mautic 已保存的 **Email DSN** 是否覆盖了系统配置。
:::

## 让收件人能够访问表单和邮件链接

Mautic 的网页入口默认设为私有。在分享落地页、表单，或发送带跟踪和退订链接的邮件之前，需要将网页入口设为公开，让收件人无需 Olares 账号也能访问这些链接。

1. 打开 Olares **设置** > **应用** > **Mautic**，在**入口**下选择 **Mautic**。
2. 在**访问策略**中，将**认证级别**设为**公开**，**认证方式**设为**无**，点击**提交**。另一个 **Mautic MCP** 入口应保持为**内部**。操作方法见[管理应用入口](../manual/olares/settings/manage-entrance.md#设置认证级别和模式)。

   :::warning 公开网页入口
   此操作会让整个 Mautic 网页入口可从互联网访问，包括登录页。管理功能仍需要 Mautic 账号登录。请使用强管理员密码，并让 MCP 入口保持内部访问。
   :::

3. 使用未登录 Olares 的浏览器会话打开已发布的落地页或表单，确认不会出现 Olares 登录页。只要收件人还需要使用跟踪和退订链接，就应保持网页入口公开。

准备联系人和邮件草稿期间，可以保持网页入口私有。

## 连接 Lares 与 Mautic（可选）

应用内置的 MCP 服务器可以让 Lares 查询联系人、分组和邮件统计，每次查询最多返回对应列表中最新的 50 条记录。联系人结果包含姓名和 ID。它还可以创建邮件草稿，以及编辑由该 MCP 服务器创建且未锁定、未发送、未发布的草稿。它不能发送邮件或删除联系人。

先在同一 Olares 实例上[配置 Lares](lares.md#准备模型)，选择支持工具调用的模型。

:::warning 仅在可信网络中使用 MCP
MCP 服务器不要求 API 密钥或客户端凭据，能够访问它的客户端可以调用其工具。请将 **Mautic MCP** 保持为**内部**，并仅在可信网络中使用。
:::

1. 在 Olares **设置** > **应用** > **Mautic** > **入口**下，打开 **Mautic MCP**，复制其 **Endpoint**。使用这个入口，不要使用 Mautic 网页入口。
2. 在入口地址末尾添加 `/mcp`，避免出现两个连续斜杠。完整 URL 格式如下：

   ```text
   https://<mautic-mcp-host>/mcp
   ```

   将 `<mautic-mcp-host>` 替换为复制地址中的主机名。
3. 打开 Lares，进入**设置** > **MCP**，点击**添加服务器**，填写以下信息：

   | 设置 | 值 |
   | --- | --- |
   | **服务器名称** | `mautic` |
   | **连接方式** | `Streamable HTTP` |
   | **MCP URL** | 前面准备好的、以 `/mcp` 结尾的完整 URL |
   | **请求头** | 留空 |

4. 点击**保存**，等待工具加载完成。
5. 新建对话，发送：

   ```text
   使用 Mautic MCP 的 list_segments 工具，列出我已有的联系人分组。
   不要创建或修改任何内容。
   ```

   确认 Lares 调用了 `list_segments` 并展示返回结果。如果尚未创建分组，返回空列表是正常情况。

使用草稿开展营销活动前，请在 Mautic 的 **Channels** > **Emails** 中检查内容。

## 常见问题

### 为什么首次登录就要求重置密码？

如果提示“Your password is too weak. Please reset it.”，说明密码强度未通过 Mautic 的校验。点击 **Forgot your password?**，输入 `admin` 或该 Mautic 账号的邮箱，通过邮件中的链接设置更强的密码。

如果账号邮箱不可用且无法登录，请让 Olares 管理员修正已有 Mautic 账号的邮箱，或协助恢复密码。修改 SMTP 发件地址不会改变重置邮件的收件人。

### 为什么收不到密码重置邮件？

先检查 Mautic 账号绑定的邮箱，不要只检查 SMTP 发件地址。如果其他管理员可以登录，可以让其在 **Settings** > **Users** 中检查账号。

再检查垃圾邮件文件夹，并从 **Email Settings** 测试发信。认证失败、连接失败和投递延迟的原因不同，请按实际提示参照 [SMTP 故障排查](../manual/configure-smtp.md#常见问题)。

### 需要自己为营销活动添加定时任务吗？

Olares 应用包已经运行分组更新、营销活动、定时邮件、报表和导入的后台任务，以及邮件队列处理程序。分组和营销活动任务在每个 15 分钟周期的不同时间执行，因此更新不会立即完成，完整流程也可能涉及多个任务。无需为这些内置任务另行添加定时计划。

## 了解更多

完成上述配置后，可以按照以下 Mautic 官方指南开展日常操作。要创建邮件营销活动，可以先准备联系人和分组，再准备邮件，最后在 Campaign Builder 中编排流程。

- [添加联系人](https://docs.mautic.org/en/7.2/contacts/manage_contacts.html#add-new-contact)或[导入联系人名单](https://docs.mautic.org/en/7.2/contacts/import_contacts.html)。
- [创建分组](https://docs.mautic.org/en/7.2/segments/manage_segments.html#creating-a-segment)：按条件组织受众。
- [选择邮件类型](https://docs.mautic.org/en/7.2/channels/emails.html#email-types)：自动化流程使用模板邮件，面向分组群发使用分组邮件。正式发送给受众前，可以[发送样例邮件](https://docs.mautic.org/en/7.2/channels/emails.html#sending-an-example-email)检查内容。
- [创建表单](https://docs.mautic.org/en/7.2/components/forms.html#creating-a-new-form)：收集访客信息。
- [搭建营销活动](https://docs.mautic.org/en/7.2/campaigns/campaign_builder.html#getting-started-with-campaign-builder)：连接联系人来源、操作、条件和延迟。
