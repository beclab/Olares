---
outline: [2, 3]
description: 查看 Nextcloud 在 Olares 上自动挂载的主目录和外部存储，检查访问权限并核对文件。
head:
  - - meta
    - name: keywords
      content: "Olares, Nextcloud, 外部存储, 文件访问"
app_version: "1.0.34"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/nextcloud.md)为准。
:::

# 在 Nextcloud 中访问 Olares 文件

Olares 上的 Nextcloud 会自动挂载主目录和外部存储。在 Nextcloud 和 Olares 文件管理器中，你访问的是同一份文件。

## 设置管理员账号

1. 确认 Olares 版本为 1.12.7 或更高版本，且已安装 **RabbitMQ** 4 或更高版本。如有需要，请联系 Olares 管理员从应用市场安装 RabbitMQ。
2. 在应用市场安装 **Nextcloud**，设置管理员用户名 `NEXTCLOUD_ADMIN_USER` 和密码 `NEXTCLOUD_ADMIN_PASSWORD`。用户名至少 3 个字符，只能使用字母和数字，且至少包含一个字母。密码至少 8 位，须包含大小写字母、数字和特殊字符。
3. 从启动台打开 Nextcloud，用刚设置的账号和密码登录。

## 检查存储和访问权限

1. 点击头像，打开 **Administration settings** > **External storage**。新安装的实例中会有以下两项。

   | Nextcloud 中的文件夹 | 本地路径 | Olares 文件管理器中的位置 |
   |:---|:---|:---|
   | **Home Storage** | `/home_storage` | 主目录 |
   | **External Storage** | `/external_storage` | 外部存储 |

2. 添加其他 Nextcloud 用户前，检查这两行的 **Available for** 设置。如果只有自己需要访问，请只选择自己的账号并保存。若允许所有人访问，其他 Nextcloud 用户也可能看到整个目录。
3. 在 Olares 文件管理器的主目录下放一个测试文件。回到 Nextcloud，打开 **Files** > **Home Storage**，确认能看到这个文件。

如果从旧版本升级，原有的[本地存储挂载](https://docs.nextcloud.com/server/stable/admin_manual/configuration_files/external_storage/local.html)可能沿用之前的名称。添加新挂载前，请先核对已有的本地路径和访问权限。

## 了解更多

- [管理 Nextcloud 用户和群组对外部存储的访问权限](https://docs.nextcloud.com/server/stable/admin_manual/configuration_files/external_storage_configuration_gui.html#user-and-group-permissions)
