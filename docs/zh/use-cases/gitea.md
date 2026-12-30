---
outline: [2, 3]
description: Gitea 在 Olares 设备上托管 Git 仓库。站点默认使用公开入口，仓库可以单独设为私有。
head:
  - - meta
    - name: keywords
      content: "Olares, Gitea, Git, 仓库, 访问令牌"
app_version: "1.0.31"
doc_version: "1.1"
doc_updated: "2026-12-30"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/gitea.md)为准。
:::

# 在 Gitea 中创建并克隆仓库

Gitea 在 Olares 设备上托管 Git 仓库。站点默认使用公开入口，仓库可以单独设为私有。

安装 Gitea 需要 Olares 1.12.7 或更高版本。

## 初始化 Gitea

:::warning 升级前检查 SSH 设置
升级前，请备份应用和数据库。Gitea 现在使用内置 SSH 服务，端口仍为 22。如果你自定义过 OpenSSH 配置，请先检查这些设置。
:::

1. 在应用市场安装 Gitea。从启动台打开应用，及时完成初始化。
2. 保留 Olares 预填的 PostgreSQL 设置，确认基础地址使用当前访问的 HTTPS 域名。展开管理员账号设置，填写用户名、邮箱和密码，完成安装。
3. 登录后创建名为 `notes` 的私有仓库，选择使用 README 初始化仓库。

## 通过 HTTPS 克隆

1. 打开仓库并复制 HTTPS 克隆地址。在 Gitea 账号设置中打开**应用**，创建允许访问私有仓库且具有 `read:repository` 权限的令牌。
2. 在装有 Git 的电脑上打开终端，执行以下命令，将示例地址替换为复制的地址。

   ```bash
   git clone https://gitea.example.com/alex/notes.git
   ```
3. 按提示输入 Gitea 用户名，在密码提示处粘贴令牌。在本地 `notes` 文件夹中查看 README。

## 了解更多

- [了解 Gitea 访问令牌的权限范围](https://docs.gitea.com/zh-cn/development/api-usage/)
- [为 Market Source 单独创建令牌](../manual/market-source-access-token.md#gitea)
