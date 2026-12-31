---
outline: [2, 3]
description: GitLab 为项目网站和配套服务提供多个 Olares 入口。请从 GitLab 主入口管理项目并复制仓库地址。
head:
  - - meta
    - name: keywords
      content: "Olares, GitLab, Git, HTTPS, 访问令牌"
app_version: "1.0.22"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/gitlab.md)为准。
:::

# 从 Olares 克隆 GitLab 项目

GitLab 为项目网站和配套服务提供多个 Olares 入口。请从 GitLab 主入口管理项目并复制仓库地址。

## 创建私有项目

1. 在 Olares 1.12.6 或更高版本的应用市场安装 GitLab，为 `root` 设置独立的初始密码。使用 8–128 个字符，包含大小写字母、数字和符号。避开姓名及 `gitlab`、`devops`、`root` 等字样。
2. 从启动台打开 **GitLab**，使用 `root` 和初始密码登录。检查公开站点的[注册权限](https://docs.gitlab.com/administration/settings/sign_up_restrictions/)，为日常操作[创建普通用户](https://docs.gitlab.com/user/profile/account/create_accounts/)。
3. 使用普通用户登录，新建名为 `notes` 的空白项目，将可见性设为私有，选择使用 README 初始化仓库。

## 连接电脑上的 Git

1. 在项目中打开**代码**菜单，复制 HTTPS 克隆地址。为该用户创建[个人访问令牌](https://docs.gitlab.com/user/profile/personal_access_tokens/)，授予 `read_repository` 权限并设置到期日期。
2. 在装有 Git 的电脑上打开终端，将示例地址替换为复制的地址后执行命令。

   ```bash
   git clone https://gitlab.example.com/alex/notes.git
   ```
3. 输入普通用户的用户名，在密码提示处粘贴令牌。打开本地 `notes` 目录，查看 README。

## 了解更多

- [克隆 GitLab 仓库](https://docs.gitlab.com/topics/git/clone/)
- [为 Market Source 单独创建令牌](../manual/market-source-access-token.md#gitlab)
