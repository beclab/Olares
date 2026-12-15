---
outline: [2, 3]
description: 了解如何在 GitHub、GitLab 或 Gitea 创建个人访问令牌，并将应用仓库连接到 Market Source。
head:
  - - meta
    - name: keywords
      content: Olares, Market Source, GitHub 令牌, GitLab 令牌, Gitea 令牌, 个人访问令牌, 自建应用商店
---

# 为 Market Source 创建访问令牌

Market Source 需要访问令牌来连接或新建存放应用配置的仓库，并配置更新通知。按下方对应平台的步骤生成令牌，再回到 Market Source 填写。

## GitHub

1. 打开 [GitHub](https://github.com)，登录拥有或有权管理该仓库的账号。
2. 点击右上角的个人头像，选择 **Settings**。
3. 在左侧栏底部点击 **Developer settings**。
4. 展开 **Personal access tokens**，选择 **Fine-grained tokens**，然后点击 **Generate new token**。
5. 如果出现 **Confirm access**，按提示完成身份验证，例如输入身份验证器当前显示的验证码并点击 **Verify**。
6. 在 **New fine-grained personal access token** 页面填写令牌基本信息：
   - **Token name**：输入唯一名称，例如 `market-source`。
   - **Description**：选填，可备注该令牌的用途。
   - **Resource owner**：选择仓库归属的个人账号或组织，令牌只能修改该归属名下的资源。如果需要 Market Source 新建仓库，请选择你的个人账号，因为 Market Source 不会在组织下创建仓库。
   - **Expiration**：选择令牌有效期，过期后将无法继续使用。
7. 在 **Repository access** 下，根据仓库是否已存在选择授权范围：
   - 连接已有仓库：选择 **Only select repositories**，点击 **Select repositories** 下拉按钮，从列表中选择目标仓库。
   - 由 Market Source 新建仓库：选择 **All repositories**，让令牌有权创建新仓库。此选项同时会授权该账号或组织名下已有的仓库。
8. 在 **Permissions** 下配置仓库权限：

   a. 确认当前位于 **Repositories** 标签页，点击 **Add permissions**。

   b. 搜索并添加下表中的权限。每添加一项，点击右侧的 **Access: Read-only** 下拉框，选择 **Read and write**。

   | 权限 | 级别 | 用途 |
   | --- | --- | --- |
   | Contents | Read and write | 读取应用配置，写入示例应用等文件 |
   | Pull requests | Read and write | 处理应用更新的拉取请求 |
   | Webhooks | Read and write | 向 Market Source 发送仓库更新通知 |
   | Metadata | 默认只读 | GitHub 自动添加，用于读取仓库基本信息 |

   c. 如果需要 Market Source 新建仓库，还要添加 **Repository creation** 并设为 **Read and write**。

   ![GitHub 仓库权限与访问级别](/images/manual/olares/market-source-github-permissions.png#bordered)

9. 点击 **Generate token**，在确认弹窗中再次点击 **Generate token**。
10. 复制生成的令牌并妥善保存，然后再关闭页面。
11. 回到 Market Source 的**配置代码仓库**页面，将令牌粘贴到**访问令牌**。

:::warning 妥善保存访问令牌
- 生成后立即复制令牌，并保存到密码管理器或其他安全位置。关闭或刷新页面后，将无法再次查看完整令牌。
- 不要将令牌分享给他人，不要粘贴到聊天记录或公开文档中，也不要提交到代码仓库。
- 如果令牌遗失或疑似泄露，请在 GitHub 的 **Fine-grained tokens** 页面删除原令牌，按相同权限重新生成，并到 Market Source 中更新。
- 令牌过期后 Market Source 将无法访问仓库。请在到期前生成新令牌，并到 Market Source 中更新。
:::

## GitLab

1. 打开 Olares 应用市场，搜索 **GitLab**。
2. 点击**获取**，然后点击**安装**。在环境变量配置窗口中，为 `GITLAB_INITIAL_ROOT_PASSWORD` 设置密码，然后点击**确认**。
3. 安装完成后，点击**打开**。
4. 在 GitLab 登录页输入用户名 `root` 和安装时设置的密码，点击 **Sign in**。
5. 点击头像，选择 **Preferences**。
6. 在左侧 **User settings** 中展开 **Access**，点击 **Personal access tokens**。
7. 点击 **Add new token**，填写令牌基本信息：
   - **Token name**：输入唯一名称，例如 `market-source`。
   - **Description**：选填，可备注该令牌的用途。
   - **Expiration date**：选择令牌到期日期。
8. 在 **Select scopes** 下勾选 `api`，允许通过 API 读写当前账号可访问的群组和项目。如果使用 `root`，授权范围包括该实例中的所有项目。

   ![GitLab 的 Select scopes 区域中已勾选 api](/images/manual/olares/market-source-gitlab-scope.png#bordered)

9. 点击 **Generate token**。在 **Your token** 下点击 **Copy token**，复制并妥善保存令牌后再离开页面。
10. 回到 Market Source 的**配置代码仓库**页面，将令牌粘贴到**访问令牌**。

:::warning 妥善保存访问令牌
- 生成后立即复制令牌，并保存到密码管理器或其他安全位置。关闭或刷新页面后，将无法再次查看完整令牌。
- 不要将令牌分享给他人，不要粘贴到聊天记录或公开文档中，也不要提交到代码仓库。
- 如果令牌遗失或疑似泄露，请在 GitLab 的 **Personal access tokens** 页面撤销原令牌，重新勾选 `api` 权限生成新令牌，并到 Market Source 中更新。
- 令牌过期后 Market Source 将无法访问仓库。请在到期前生成新令牌，并到 Market Source 中更新。
:::

## Gitea

1. 打开 Olares 应用市场，搜索 **Gitea**。
2. 点击**获取**，然后点击**安装**。安装完成后，点击**打开**。
3. 在 **Initial Configuration** 页面展开 **Optional Settings** 下的 **Administrator Account Settings**，设置管理员用户名、邮箱和密码，然后点击 **Install Gitea**。
4. 如果出现登录页，使用刚创建的账号登录。
5. 点击右上角头像，选择 **Settings**。
6. 在左侧栏点击 **Applications**。
7. 在 **Manage Access Tokens** 下展开 **Generate New Token**，填写令牌基本信息：
   - **Token Name**：输入名称，例如 `market-source`。
   - **Repository and Organization Access**：保留 **All (public, private, and limited)**，并将 **issue**、**repository** 和 **user** 设为 **Read and Write**，其余保留 **No Access**。

   ![Gitea 权限表中，issue、repository 和 user 已选中 Read and Write](/images/manual/olares/market-source-gitea-permissions.png#bordered)

8. 点击 **Generate Token**。
9. 点击成功提示中的 **Copy**，在离开页面前妥善保存令牌。完整令牌只显示一次。
10. 回到 Market Source 的**配置代码仓库**页面，将令牌粘贴到**访问令牌**。

:::warning 妥善保存访问令牌
- 生成后立即复制令牌，并保存到密码管理器或其他安全位置。关闭或刷新页面后，将无法再次查看完整令牌。
- 不要将令牌分享给他人，不要粘贴到聊天记录或公开文档中，也不要提交到代码仓库。
- 如果令牌遗失或疑似泄露，请在 Gitea 的 **Applications** 页面删除原令牌，按相同权限重新生成，并到 Market Source 中更新。
:::
