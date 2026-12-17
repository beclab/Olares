---
outline: [2, 3]
description: 在 Olares 中配置 Hugging Face 访问权限，让应用下载受限模型或私有模型。了解如何申请模型访问权限、创建只读令牌、填写系统变量并检查下载结果。
head:
  - - meta
    - name: keywords
      content: Olares, Hugging Face 令牌, 受限模型, 私有模型, 只读令牌, 系统环境变量, OLARES_SYSTEM_HUGGINGFACE_TOKEN
---
# 配置 Hugging Face 访问权限

下载 Hugging Face 上的受限模型或私有模型，需要同时满足两个条件：账号有权访问模型，应用使用的令牌有权读取模型。创建令牌并不会自动获得模型访问权限。

本文适用于从 Olares 系统环境变量读取 Hugging Face 令牌的应用。如果应用在自己的设置页面要求填写令牌，先完成下方的访问申请和令牌创建步骤，再按应用指南填写。

## 申请受限模型的访问权限

大多数公开模型无需申请访问权限。对于受限模型，请使用之后创建令牌的同一账号完成以下步骤：

1. 登录 [Hugging Face](https://huggingface.co/)。
2. 打开应用指南中的模型链接，或在 Hugging Face 上搜索完整的模型名称，例如 `pyannote/segmentation-3.0`。
3. 按照模型页面的提示同意使用条款或提交访问申请。
4. 在模型页面确认是否已获得访问权限。部分模型发布者需要手动审核申请。

如果应用需要多个受限模型，请使用同一账号，针对每个模型重复第 2 至 4 步。

如果使用的是私有模型，请仓库所有者或组织管理员为你的账号授予访问权限。受限模型的申请要求见 [Hugging Face 模型访问说明](https://huggingface.co/docs/hub/models-gated)。

## 创建只读令牌

如果已有能读取所需模型的令牌，可以直接[在 Olares 中配置令牌](#在-olares-中配置令牌)。

1. 登录有权访问所需模型的 Hugging Face 账号。
2. 打开 [Access Tokens](https://huggingface.co/settings/tokens)，开始创建新令牌。
3. 选择 **Read**，输入便于识别的名称，例如 `Olares model downloads`。
4. 创建并复制令牌。

如果使用 **Fine-grained**（细粒度）令牌，请为它授予所有所需仓库的读取权限，包括受限仓库的读取权限。详见 [Hugging Face 令牌权限说明](https://huggingface.co/docs/hub/security-tokens)。

## 在 Olares 中配置令牌

修改共享的系统变量会影响所有引用它的应用。替换已有令牌前，先确认应用引用的变量。

1. 找到应用引用的 Hugging Face 令牌变量，记下完整名称。
   - 在应用市场打开应用详情页，查看**所需权限**下的**使用系统环境变量**。在方括号中找到以 `HUGGINGFACE_TOKEN` 结尾的变量名，记下完整名称。

     例如，Whisper-WebUI 的 `HF_TOKEN` 来自 `OLARES_SYSTEM_HUGGINGFACE_TOKEN`。在系统设置中需要修改的是后者。

     ![Whisper-WebUI 的 HF_TOKEN 引用了 OLARES_SYSTEM_HUGGINGFACE_TOKEN。](/images/zh/manual/olares/market-hugging-face-token.webp#bordered)

   - 如果应用已安装，也可以打开**设置** > **应用**，选中应用，进入**管理环境变量**。将鼠标悬停在令牌字段（如 `HF_TOKEN`）旁的信息图标上，记下提示中“值来自”后面的变量名。

2. 打开**设置** > **高级** > **管理系统环境变量**。
3. 找到第 1 步记下的变量，点击右侧的铅笔图标。

   如果看不到铅笔图标，请联系 Olares 管理员配置该变量。

4. 将令牌粘贴到**值**中，然后点击**确认**。
5. 点击页面底部的**应用**，使待应用的修改生效。

## 检查模型访问是否正常

返回应用指南，继续安装应用或重试模型下载，确认所需模型能够下载成功。

如果下载时提示没有访问权限，请检查：

- 创建令牌的账号是否有权访问报错中的模型仓库。申请仍在审核中时，还不能下载。
- 令牌是否仍然有效，读取权限是否包含所需仓库。
- 修改的是否是应用实际引用的系统变量。如果应用使用独立设置，是否已在应用内填写令牌。

对于已安装的应用，新令牌何时生效取决于应用包的配置。部分应用会自动重启，另一些应用在升级或重新安装时才会读取新值。调整已有安装前，请先查看[环境变量修改的生效方式](/zh/developer/develop/app-env-vars#applyonchange)。

系统变量的通用操作见[设置系统级环境变量](manage-system-env.md)。
