---
outline: [2, 3]
description: Mattermost 在 Olares 上默认使用公开入口。能访问该地址的人可以打开登录页，团队成员和频道权限由 Mattermost 管理。
head:
  - - meta
    - name: keywords
      content: "Olares, Mattermost, 团队聊天, 服务器地址"
app_version: "1.0.18"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/mattermost.md)为准。
:::

# 在 Mattermost 中创建团队

Mattermost 在 Olares 上默认使用公开入口。能访问该地址的人可以打开登录页，团队成员和频道权限由 Mattermost 管理。

## 创建团队

1. 在 Olares 1.12.7 或更高版本的应用市场安装 **Mattermost**。从启动台打开站点，及时创建首个管理员账号。
2. 按照初始化提示创建团队，填写团队名称并确认团队网址。
3. 发送邀请前，先检查站点注册范围。如需在 Olares 侧限制访问，请[检查入口策略](../manual/olares/settings/manage-entrance.md)。

## 连接桌面或手机客户端

1. 从浏览器复制站点地址，只保留 `https://` 和域名，去掉团队名称和频道路径。
2. 在 Mattermost 客户端中添加服务器，填写站点地址并使用 Mattermost 账号登录。
3. 确认客户端中显示了你的团队和频道。如果无法连接，请在同一设备的浏览器中打开该地址，检查是否出现 Olares 登录提示。

## 了解更多

- [创建和管理 Mattermost 团队](https://docs.mattermost.com/end-user-guide/collaborate/organize-using-teams.html)
- [邀请成员加入工作空间](https://docs.mattermost.com/end-user-guide/collaborate/invite-people.html)
