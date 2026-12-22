---
outline: [2, 3]
description: 在 Olares 上区分 AdGuard Home 和 Unbound 的管理入口与 DNS 端口，在一台局域网设备上测试解析和过滤。
head:
  - - meta
    - name: keywords
      content: "Olares, AdGuard Home 和 Unbound, 局域网 DNS, 广告过滤"
app_version: "AdGuard Home 1.0.12, Unbound 1.0.10"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/adguard-home-unbound.md)为准。
:::

# 在局域网中测试 AdGuard Home 和 Unbound

AdGuard Home 可以过滤 DNS 请求，Unbound 可以递归解析域名。两个应用都需要由 Olares 管理员安装，可以按需单独使用。

| 应用及最低 Olares 版本 | 管理方式 | DNS 端口（TCP 和 UDP） |
|:---|:---|:---|
| AdGuard Home（1.12.6） | 网页设置向导和控制台 | `53` |
| Unbound（1.12.7） | 在 **Unbound Terminal** 中编辑 `unbound.conf` | `5335` |

## 测试 DNS 服务

1. 从应用市场安装所需应用。如果安装了 AdGuard Home，从启动台打开设置向导，保留网页端口 `80` 和 DNS 端口 `53`，设置管理员账号和密码。Unbound 会保留配置，使用递归解析时需要允许通过端口 `53` 向外发送 DNS 请求。
2. [查找 Olares 的局域网 IP](../manual/best-practices/local-access.md)。在同一局域网内找一台装有 `dig` 的电脑，将下方的 `192.168.1.20` 替换为该 IP，运行对应应用的命令。

   ```sh
   # AdGuard Home
   dig @192.168.1.20 -p 53 example.org

   # Unbound
   dig @192.168.1.20 -p 5335 example.org
   ```

3. 检查 **ANSWER SECTION** 中是否有解析出的 IP 地址。测试 AdGuard Home 时，还应在 **Query Log** 中确认能看到本次请求。

## 在一台设备上试用过滤功能

记下这台设备原来的 DNS 设置。AdGuard Home 测试成功后，再将这台设备的 DNS 服务器改为 Olares 的局域网 IP。大多数设备默认使用端口 `53`，无法直接指定 Unbound 的 `5335` 端口。如果网页无法打开，请恢复原来的 DNS 设置。

## 了解更多

- [在设备上使用 AdGuard Home 过滤 DNS 请求](https://adguard-dns.io/kb/adguard-home/getting-started/)
- [用 unbound.conf 配置 Unbound 解析服务](https://unbound.docs.nlnetlabs.nl/en/latest/manpages/unbound.conf.html)
