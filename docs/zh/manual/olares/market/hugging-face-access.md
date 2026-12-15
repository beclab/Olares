---
outline: [2, 3]
description: 了解哪些 Hugging Face 模型需要令牌、如何申请访问权限，以及如何在 Olares 中配置只读令牌。
---
# 在 Olares 中配置 Hugging Face 访问权限

下载 Hugging Face 上的大多数公开模型无需令牌。Olares 应用下载受限模型或私有模型时需要只读令牌。创建令牌的 Hugging Face 账号必须有权访问这些模型。

本文介绍如何申请受限模型的访问权限、创建只读令牌并在 Olares 中配置令牌。

## 申请受限模型的访问权限

1. 登录你的 Hugging Face 账号。
2. 打开应用指南中的模型链接，或在 Hugging Face 上搜索完整的模型名称，例如 `pyannote/segmentation-3.0`。
3. 按照模型页面的提示同意使用条款或提交访问申请。
4. 在模型页面确认是否已获得访问权限。部分模型发布者需要手动审核申请。

如果应用需要多个受限模型，请使用同一账号，针对每个模型重复第 2 至 4 步。

## 创建只读令牌

如果已有能读取所需模型的令牌，可以直接[在 Olares 中配置令牌](#在-olares-中配置令牌)。

1. 登录有权访问所需模型的 Hugging Face 账号。
2. 点击右上角的头像，进入 **Settings** > **Access Tokens**。
3. 点击 **Create new token**，选择 **Read**，然后输入令牌名称。
4. 创建并复制令牌。

## 在 Olares 中配置令牌

1. 找到应用读取 Hugging Face 令牌所用的变量。
   - 在应用市场打开应用详情页，查看**所需权限**下的**使用系统环境变量**。在方括号中找到以 `HUGGINGFACE_TOKEN` 结尾的变量名，记下完整名称。

     ![Whisper-WebUI 的应用市场详情页在 HF_TOKEN 右侧显示 OLARES_SYSTEM_HUGGINGFACE_TOKEN。](/images/zh/manual/olares/market-hugging-face-token.webp#bordered)

   - 如果应用已安装，也可以打开**设置** > **应用**，选中应用，进入**管理环境变量**。将鼠标悬停在令牌字段（如 `HF_TOKEN`）旁的信息图标上，记下提示中“值来自”后面的变量名。

2. 打开**设置** > **高级** > **管理系统环境变量**。
3. 找到第 1 步记下的变量，点击右侧的铅笔图标。

   :::tip
   如果看不到铅笔图标，请联系 Olares 管理员配置该变量。
   :::

4. 将令牌粘贴到**值**中，然后点击**确认**。
5. 点击**应用**。

修改共享的系统环境变量会影响所有引用该变量的应用。详情请参阅[设置系统级环境变量](../../manage-system-env.md)。
