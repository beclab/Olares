---
outline: [2, 3]
description: 在 Olares 上设置 Owncast 管理员密码和推流密钥，通过局域网从 OBS Studio 推流并查看直播画面。
head:
  - - meta
    - name: keywords
      content: "Olares, Owncast, RTMP, OBS Studio, 直播推流"
app_version: "1.0.24"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/owncast.md)为准。
:::

# 用 OBS Studio 向 Owncast 推流

从启动台打开 **Owncast** 就能进入观看页。管理频道时使用 `/admin` 地址，OBS Studio 则通过 RTMP 发送视频。

## 设置密码和推流密钥

1. 在 Olares 1.12.7 或更高版本的应用市场安装 **Owncast**。打开应用，在网站地址末尾加上 `/admin`。
2. 首次安装后，用 `admin` 和 `abc123` 登录[管理后台](https://owncast.online/docs/installation/)。立即修改管理员密码，并单独设置一个新的推流密钥。
3. 打开 Olares **设置** > **应用** > **Owncast**，选择 **Owncast** 入口。只复制**端点**中的域名，去掉 `https://` 和后面的路径。

## 测试推流

1. 在同一局域网的电脑上打开 OBS Studio，进入**设置** > **直播**，将**服务**设为**自定义**。
2. 在**服务器**中填写 `rtmp://<owncast-host>:1935/live`，将 `<owncast-host>` 替换为刚复制的域名。在**推流码**中粘贴新密钥，应用设置。
3. 所有能访问频道的人都能看到直播。先用一张测试图片作为来源，点击**开始直播**。
4. 从启动台打开频道，确认能看到图片。测试结束后，在 OBS 中点击**停止直播**。

如果 OBS 无法连接，请检查域名能否解析到本地地址，以及电脑能否访问 TCP 端口 `1935`。

## 了解更多

- [将推流软件连接到 Owncast](https://owncast.online/docs/broadcasting/#pointing-your-software-to-owncast)
