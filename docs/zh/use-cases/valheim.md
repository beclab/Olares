---
outline: [2, 3]
description: 在 Olares 上搭建英灵神殿专用服务器，邀请好友通过局域网、LarePass 专用网络或跨平台加入码进入同一个世界，并定时备份存档。
head:
  - - meta
    - name: keywords
      content: "Olares, Valheim, 英灵神殿, 专用服务器, 多人联机, 跨平台, 世界存档备份"
app_version: "1.0.6"
doc_version: "1.1"
doc_updated: "2026-12-09"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/valheim.md)为准。
:::

# 在 Olares 上与好友共建英灵神殿世界

把 Valheim Server 部署在 Olares 上，即使服主离线，好友也能继续游玩同一个世界。玩家从《英灵神殿》加入，服主则从启动台打开 Valheim Console 管理服务器。原版服务器最多支持 10 人同时在线。

## 学习目标

- 创建有密码保护的世界，找到可以分享给好友的服务器地址或加入码。
- 按照大家的游戏时间安排存档备份和服务器重启。
- 授予玩家管理权限，以便在游戏中维护秩序。

## 准备工作

- 一台运行 Olares 1.12.7 或更高版本的 amd64 设备，可以联网从 Steam 下载专用服务端。
- 每位玩家的设备上都已安装《英灵神殿》。

## 安装服务器

1. 打开应用市场，搜索“Valheim Server”。
2. 点击**获取**，然后点击**安装**。搭建 Steam 私人服务器时，将 **SERVER_PUBLIC** 和 **CROSSPLAY** 保持为 `false`。确认安装前，填写以下字段。

   | 字段 | 填写内容 |
   | --- | --- |
   | **SERVER_NAME** | 取一个好友容易辨认的服务器名称。 |
   | **WORLD_NAME** | 保留默认的 `Dedicated`，或为存档取名。世界名称在安装时确定。 |
   | **SERVER_PASS** | 设置至少 5 个字符的密码。避开空白字符和双引号，服务器名称中也不能包含该密码。私下将密码发给玩家。 |

3. 等待 Steam 下载服务端并生成世界。在控制面板中打开 Valheim 工作负载，查看 `valheim` 容器的日志。看到 `Game server connected` 后即可邀请好友。

## 邀请好友加入

Valheim Console 保持私有即可。服主登录 Olares 后才能打开终端管理服务器。好友则在游戏里填写服务器地址或加入码，再输入游戏服务器密码进服。

Steam 玩家通过 IP 直连时，请关闭跨平台联机（Crossplay）。如果有好友使用 Xbox 或 Microsoft Store 版，请使用跨平台加入码。

### 在同一局域网内加入

1. 确认 Olares 设备运行原生 Linux，并通过网线连接网络。在 Olares 中打开**设置** > **网络** > **Overlay 网关**，由超级管理员启用网关，再为 Valheim Server 打开 Overlay，等待应用重启。详见[管理应用的 Overlay 网关](../manual/olares/settings/overlay-gateway.md)。
2. 复制 **Valheim** 旁的地址，保留端口 `2456`。另一个入口 **Valheim Query** 使用 `2457`，供 Steam 查询服务器信息。
3. 在游戏中打开**加入游戏**，选择通过 IP 添加服务器，输入刚复制的地址，例如 `192.168.1.102:2456`。按提示输入服务器密码。

### 通过 LarePass 专用网络远程加入

此方式仅适用于玩家电脑已获准通过专用网络访问服主 Olares 的情况。开启连接到其他 Olares 的 LarePass 专用网络，并不会获得这台服务器的访问权限。没有该权限的好友可以[通过跨平台加入码加入](#通过跨平台加入码加入)。

1. 在运行游戏的电脑上，使用有权访问服主 Olares 的账号登录 LarePass，再开启 [LarePass 专用网络](../manual/get-started/local-access.md)。
2. 服主在 Olares 中打开**设置** > **应用**，进入 Valheim Console。在标题为 **terminal** 的页面复制 **Endpoint**。

   ![terminal 入口的 Endpoint，地址为 https://02ad7d92.gametest.olares.com](/images/manual/use-cases/valheim-locate-address.png#bordered){width=80%}

3. 打开**导出端口**，选择 **valheim** 这一项，使用其中的 **Exported port**。本例中本地端口是 `2456`，导出端口是 `48456`。**valheimquery** 这一项用于 Steam 查询服务器信息。

   ![Valheim 的导出端口，本地端口 2456 对应导出端口 48456](/images/manual/use-cases/valheim-exported-port.png#bordered){width=80%}

4. 把 Endpoint 里的域名和导出端口一起发给玩家。填进游戏的地址不要带 `https://`。按本例，Endpoint 显示的是 `https://02ad7d92.gametest.olares.com`，应分享 `02ad7d92.gametest.olares.com:48456`。
5. 在游戏的**加入游戏**页面通过 IP 添加这个地址，并输入服务器密码。

   ![《英灵神殿》加入游戏列表，显示局域网地址 192.168.1.102:2456 和 LarePass 地址 02ad7d92.gametest.olares.com:48456](/images/manual/use-cases/valheim-lan-joined-world.png#bordered){width=90%}

### 通过跨平台加入码加入

1. 在 Olares 中打开**设置** > **应用** > **Valheim Server**，在**环境变量**下点击**管理环境变量**。
2. 点击 **CROSSPLAY** 右侧的编辑图标，选择 `true`，然后点击**确认**。再点击**应用**，等待服务器重启并向 PlayFab 注册。
3. 从启动台打开 Valheim Console，运行 `cat /config/join-code.txt` 查看当前加入码，再把加入码和服务器密码发给好友。
4. 让好友在《英灵神殿》中选择**加入游戏** > **添加服务器**，输入加入码，再按提示输入服务器密码。同一局域网内的玩家也使用加入码。

玩家通过 PlayFab 中继进入世界，无需 Olares 账号或 LarePass 专用网络。**SERVER_PUBLIC** 可以保持为 `false`，路由器也无需配置端口转发。

使用加入码时，服务器会通过互联网连接 PlayFab 中继，因此即使玩家在同一局域网，也会占用服主的宽带。Olares Space 只统计经过其反向代理的流量，所以这次联机不会消耗[反向代理流量配额](../manual/space/manage-olares.md)。

## 管理世界存档和玩家

### 安排备份和重启

选择适合大家游戏时间的备份和重启计划：

| 设置 | 默认值 | 其他选项 |
| --- | --- | --- |
| **BACKUPS_MAX_AGE** | `3`，保留最近 3 天的备份 | 输入正整数，单位为天。 |
| **BACKUPS_CRON** | `5 * * * *`，每小时第 05 分钟 | `0 */6 * * *` 表示每 6 小时一次，`5 0 * * *` 表示每天 00:05。 |
| **RESTART_CRON** | `10 5 * * *`，每天 05:10，且当时没有玩家在线 | `10 3 * * *` 表示每天 03:10，`10 5 * * 1` 表示每周一 05:10。 |

1. 在 Olares 中打开**设置** > **应用** > **Valheim Server**，在**环境变量**下点击**管理环境变量**。
2. 点击设置项右侧的编辑图标，修改值后点击**确认**。如需修改其他设置项，重复此操作。
3. 点击**应用**，等待游戏服务器重启。如果原有终端标签页断开，在 Valheim Console 中新建标签页即可。

计划使用 Olares 用户时区。可在 Valheim Console 中运行 `date` 核对服务器时间。到了备份时间，打开**文件管理器** > **Data** > **valheim** > **backups**，查看带时间戳的 `worlds-*.zip`。当前世界存档位于 `Data/valheim/worlds_local`。

### 添加游戏管理员

1. 让玩家在游戏中按 **F2**，复制完整的平台用户 ID，保留前缀和大小写。

   ![按 F2 打开的玩家列表，平台用户 ID 为 V_765611981468988280](/images/manual/use-cases/valheim-player-id-f2.png#bordered){width=90%}

2. 在 Valheim Console 中将 ID 添加到 `/config/adminlist.txt`，每行一个。运行以下命令，按提示粘贴 ID。已有条目会保留。

   ```bash
   if printf 'Platform user ID: ' && read -r player_id && [ -n "$player_id" ]; then
     grep -Fxq -- "$player_id" /config/adminlist.txt || printf '%s\n' "$player_id" >> /config/adminlist.txt
   fi
   ```

3. 等待 10–15 秒，让服务器读取更新后的名单，无需重启服务器。
4. 让玩家在《英灵神殿》的游戏设置中启用开发者控制台，进入世界后按 **F5** 打开它。在这个游戏内控制台运行 `banned`，即可检查管理员权限，不会改变其他玩家的状态。如果无法打开控制台，请参阅[官方控制台设置说明](https://www.valheimgame.com/support/how-to-enable-developer-mode/)，了解如何在不同平台使用 `-console` 启动参数。

## 了解更多

- [管理应用的 Overlay 网关](../manual/olares/settings/overlay-gateway.md)：为 Valheim Server 打开局域网访问。
- [管理应用环境变量](../manual/olares/settings/manage-app-env.md)：修改备份、重启和跨平台联机设置。
- [Valheim 官方专用服务器指南](https://www.valheimgame.com/support/a-guide-to-dedicated-servers/)：查看可用的管理命令。
