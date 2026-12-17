---
description: 在 Olares 中配置系统级环境变量，为所有应用全局应用通用设置，例如第三方 API 密钥。
head:
  - - meta
    - name: keywords
      content: Olares, 系统级环境变量, OLARES_USER, API 密钥, 全局设置
---
# 设置系统级环境变量

从 Olares 1.12.2 版本开始，你可以为应用配置系统级环境变量。这样就能全局应用通用设置，而无需为每个应用单独配置。

如需设置邮箱发信，请参阅[配置 SMTP 发信](/zh/manual/configure-smtp)，查看 Gmail、iCloud Mail、Yahoo Mail 和 Fastmail 的完整填写表。

变量主要分为两大类：

| 类别 | 描述 | 权限 |
|:----|:----|:----|
| 系统配置 | 核心系统运行所需的预定义变量。<br><br>例如：`OLARES_SYSTEM_CDN_SERVICE` | 不能删除。为保障稳定性，系统会锁定部分变量并将其置灰，但你可以编辑其他变量的值。 |
| 用户信息 | 自定义或预定义的用户级变量，例如第三方 API 密钥。<br><br>例如：`OLARES_USER_CUSTOM_OPENAI_APIKEY` | 可以添加、编辑和删除。系统会自动为你创建的任何自定义键添加 `OLARES_USER_` 前缀。 |

管理环境变量的步骤如下：

1. 前往**设置** > **高级** > **管理系统环境变量**。

    ![设置中的系统环境变量](/images/zh/manual/olares/sys-env-var1.png#bordered){width=65%}

2. 添加新的自定义变量：

    a. 点击**添加环境变量**。

    b. 在**键**字段中，输入你的自定义键名，该名称将附加到 `OLARES_USER_` 前缀之后。

    c. 在**值**字段中，填入数值。

    d. 从**类型**列表中，选择数据类型。

    e. 可选：提供描述。

    f. 点击**保存**。

    g. 点击页面底部的**应用**。

3. 修改变量：

    a. 在列表中找到目标变量，然后点击 <i class="material-symbols-outlined">edit_square</i>。没有此图标的变量已被锁定，无法更改。

    b. 在**编辑环境变量**窗口中，更新变量的值。

    c. 点击**确认**保存更改。

    d. 点击页面底部的**应用**。

4. 删除变量：

    a. 找到目标用户级变量，点击 <i class="material-symbols-outlined">delete</i>。

    b. 点击**确认**。

    c. 点击页面底部的**应用**。

## 了解更多

- 如需单独修改某个应用的设置，请参阅[配置应用环境变量](olares/settings/manage-app-env.md)。
- 如需下载受限模型或私有模型，请参阅[在 Olares 中配置 Hugging Face 访问权限](olares/market/hugging-face-access.md)。
