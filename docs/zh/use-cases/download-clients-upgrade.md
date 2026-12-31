---
outline: deep
description: 查看 Deluge、NZBGet 和 Transmission 的默认下载目录，或在升级 Olares 后更新下载客户端的旧路径。
head:
  - - meta
    - name: keywords
      content: Olares, 下载客户端, qBittorrent, NZBGet, Transmission, Deluge, 更新, 1.12.6
app_version: "1.0.x"
doc_version: "1.2"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/download-clients-upgrade.md)为准。
:::

# 下载客户端更新说明

本文介绍更新到 Olares V1.12.6 后，如何修改下载客户端的默认下载路径。新的统一目录挂载结构让 *Arr 应用和下载客户端使用相同的路径，因此你可能需要修改原有的下载位置。

如果你还使用 Sonarr 或 Radarr 等 *Arr 应用，请参阅 [*Arr 应用更新说明](./arrs-upgrade.md)，了解应用连接和根文件夹的变化。

## 查看新安装应用的默认下载目录

如果刚安装以下版本，可以在文件管理器中直接查看下载结果。后文的路径调整步骤适用于沿用旧配置的实例。

| 客户端和应用包版本 | 应用内的默认下载目录 | 文件管理器中的位置 |
|:---|:---|:---|
| [Deluge](https://deluge.readthedocs.io/en/deluge-2.2.0/modules/deluge.core.html#deluge.core.torrent.Torrent.set_download_location) 1.0.18 | `/olares/userdata/home/Downloads/deluge` | `Home/Downloads/deluge` |
| [NZBGet](https://nzbget.com/documentation/nzbget-path-and-folder-structure-guide/) 1.0.27 | `/olares/userdata/home/Downloads/nzbget` | `Home/Downloads/nzbget` |
| [Transmission](https://github.com/transmission/transmission/blob/main/docs/Editing-Configuration-Files.md#files-and-locations) 1.0.24 | `/olares/userdata/home/Downloads/transmission` | `Home/Downloads/transmission` |

完成一次小文件下载后，核对文件管理器中的文件名。如果找不到文件，请检查任务的实际保存位置。NZBGet 的中间目录为 `nzbget/inter`，Transmission 的临时目录为 `transmission/incomplete`，两者都位于 `Home/Downloads` 下。

## qBittorrent

1. 打开 qBittorrent。
2. 在工具栏中选择**工具** > **选项**。
3. 在**选项**窗口中，进入**下载**选项卡。
4. 将**默认保存路径**从 `/downloads/home/Downloads/qBittorrent` 更新为 `/olares/userdata/home/Downloads/qBittorrent`。

   ![qBittorrent 默认保存路径](/images/manual/use-cases/update-default-save-path.png#bordered)
   
5. 向下滚动并点击**保存**。

### 更新后 qBittorrent 要求登录

如果 qBittorrent 之前允许你无需登录即可访问 WebUI，但现在提示输入凭据，可能是迁移脚本没有保留认证设置。

1. 打开 Control Hub，查看 **qBittorrent** 容器日志，找到临时用户名（通常为 `admin`）和密码。
2. 登录 qBittorrent 并确认其正常工作。
3. 根据需要设置新的用户名和密码。
4. 要恢复免密码访问：

   a. 打开 Olares 文件，编辑 `/Data/qbittorrent/qBittorrent.conf`。

   b. 在 `[Preferences]` 部分，添加或更新以下值：

      ```ini
      WebUI\Address=*
      WebUI\ServerDomains=*
      WebUI\Port=8080
      WebUI\CSRFProtection=false
      WebUI\HostHeaderValidation=false
      WebUI\LocalHostAuth=false
      WebUI\AuthSubnetWhitelistEnabled=true
      WebUI\AuthSubnetWhitelist=0.0.0.0/0, ::/0
      ```

   c. 保存文件并重启 qBittorrent。

如果问题仍然存在，请备份现有配置，删除 `qBittorrent.conf`，然后重启 qBittorrent。初始化过程将重新创建一个默认配置，并启用免密码访问。之后，你可以逐行重新应用之前的设置，以找出冲突的选项。

## NZBGet

1. 打开 NZBGet，进入**设置** > **PATHS**。
2. 更新以下路径：
   - **DestDir**：将 `/downloads/completed` 改为 `/olares/userdata/home/Downloads/nzbget/completed`
   - **InterDir**：将 `/downloads/intermediate` 改为 `/olares/userdata/home/Downloads/nzbget/intermediate`
3. 保存设置并重启 NZBGet。

## Transmission

1. 打开 Transmission，点击右上角的 <i class="material-symbols-outlined">menu</i>，然后选择**编辑首选项**。
2. 更新以下路径：
   - **下载到**：将 `/downloads/complete` 改为 `/olares/userdata/home/Downloads/transmission/complete`
   - **使用临时文件夹**：将 `/downloads/incomplete` 改为 `/olares/userdata/home/Downloads/transmission/incomplete`

## Deluge

1. 打开 Deluge，进入**首选项** > **下载**。
2. 将下载路径从 `/downloads` 更新为 `/olares/userdata/home/Downloads/deluge`。
3. 点击**应用**，然后点击**确定**。
