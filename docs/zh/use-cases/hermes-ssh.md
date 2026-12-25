---
outline: [2, 3]
description: 通过 SSH 使用 Hermes Agent 管理局域网内的 Linux 主机。配置密钥登录，检查多台主机的磁盘空间，并排查 SSH 连接问题。
head:
  - - meta
    - name: keywords
      content: Olares, Hermes Agent, AI 助手, SSH, 局域网, 密钥登录, 磁盘空间
app_version: "1.0.4"
doc_version: "1.2"
doc_updated: "2026-12-25"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/hermes-ssh.md)为准。
:::

# 使用 Hermes Agent 通过 SSH 管理局域网主机

Hermes Agent 可以通过 SSH 在局域网内的其他电脑上执行命令和脚本。在对话中告诉 Hermes 要连接哪台电脑、完成什么任务即可。具体能执行哪些操作取决于远端账号的权限。

例如，备份文件前，你可以让 Hermes 检查一台 Linux 服务器的剩余磁盘空间，也可以在同一个对话中比较多台服务器的剩余空间。

:::warning 我用的是哪个应用？
如果你使用的是 **Hermes Agent (Legacy)**，请参阅[旧版 SSH 教程](hermes-ssh-1.12.7.md)。
:::

## 学习目标

通过本文，你将学习如何：

- 配置 SSH 密钥登录并确认目标主机的身份。
- 让 Hermes 检查一台或多台主机的磁盘空间。
- 排查 SSH 连接和权限问题。

## 前提条件

- 已在 Olares 上[安装 Hermes Agent 并连接模型](hermes.md#安装-hermes-agent)。
- 局域网内有一台已开启 SSH 服务的 Linux 主机，且你的账号可以使用密钥登录。
- Olares 设备可以访问目标主机的 SSH 端口，默认为 `22`。

## 准备连接 {#prepare-the-connection}

Hermes 在独立的沙盒中运行命令和脚本，减少对应用本身的影响。Hermes 与沙盒之间的 SSH 连接已经配置好。你只需从网页终端进入沙盒，再配置从沙盒到目标主机的 SSH 连接。

本文以 `ubuntu@192.168.1.50` 为例。请将 `ubuntu` 替换为你通过 SSH 登录 Linux 主机时使用的用户名，将 `192.168.1.50` 替换为该主机的局域网 IP 地址。

:::tip 检查 Olares 的网络连通性
你用来打开 Hermes 的电脑能连接目标主机，并不代表 Olares 设备也能连接。子网间的路由、访客网络隔离或防火墙规则都可能阻止连接。
:::

1. 从启动台打开 **Hermes Agent**。
2. 在对话中展开右侧边栏，点击 **+**，选择 **Terminal**。
3. 运行以下命令连接内置沙盒。

   ```bash
   ssh -p 2222 -i /remote/id -o StrictHostKeyChecking=yes sandbox@sandbox
   ```

   连接成功后，命令提示符以 `sandbox@` 开头。端口 `2222` 用于连接沙盒。配置到目标主机的连接时，请保持此终端打开。

## 配置密钥登录

对于自动执行的任务，建议使用密钥登录。在目标主机上添加公钥后，Hermes 就可以连接该主机，无需每次输入账号密码。以下步骤将创建一对专用密钥。如果你想复用已有的密钥，请参阅[使用已有私钥](#existing-ssh-key)。

### 第 1 步：在持久化目录中保存密钥

1. 在沙盒中运行以下命令，在应用的持久化数据目录中生成一对密钥。

   ```bash
   mkdir -p /home/sandbox/.ssh
   chmod 700 /home/sandbox/.ssh
   ssh-keygen -t ed25519 -C "hermes-lan" -f /home/sandbox/.ssh/id_ed25519
   ```

   如果已有密钥，请保留原密钥，不要覆盖。要让 Hermes 自动执行任务，请确保它能使用密钥登录，无需手动输入密钥口令。为自动化任务生成专用密钥时，按两次 **Enter** 将口令留空。

2. 设置私钥的访问权限，并查看公钥。

   ```bash
   chmod 600 /home/sandbox/.ssh/id_ed25519
   cat /home/sandbox/.ssh/id_ed25519.pub
   ```

   复制完整的一行公钥。私钥保留在沙盒中，不要粘贴到对话里。

应用重启或容器重建后，`/home/sandbox` 下的文件会保留。卸载应用或删除应用数据前，请先备份密钥。每个应用副本都有独立的数据目录。如果某个副本也需要通过 SSH 连接其他主机，请为它单独配置 SSH 密钥。

### 第 2 步：在目标主机上添加公钥 {#authorize-ssh-key}

使用准备授权给 Hermes 的账号（例如 `ubuntu`）登录目标主机，然后打开终端。

如果 `~/.ssh/authorized_keys` 由管理员维护，请管理员将公钥添加到该账号的文件中，然后跳过下面的前两步，直接查看主机指纹。

1. 准备该账号的 SSH 目录。

   ```bash
   mkdir -p "$HOME/.ssh"
   chmod 700 "$HOME/.ssh"
   touch "$HOME/.ssh/authorized_keys"
   chmod 600 "$HOME/.ssh/authorized_keys"
   ```

2. 用文本编辑器打开 `$HOME/.ssh/authorized_keys`，保留已有的公钥，在文件末尾另起一行，粘贴从 Hermes 复制的公钥并保存。

3. 查看目标主机的 SSH 主机密钥指纹，供首次连接时核对。

   ```bash
   ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub
   ```

### 第 3 步：验证 SSH 连接 {#check-ssh-connection}

如果目标主机的 SSH 端口不是 `22`，请在以下两条命令的 `ubuntu@192.168.1.50` 前加上 `-p PORT`，将 `PORT` 替换为实际端口号。向 Hermes 提问时也要注明端口号。

1. 返回 Hermes Agent 的沙盒终端，连接目标主机。

   ```bash
   ssh -i /home/sandbox/.ssh/id_ed25519 \
     -o IdentitiesOnly=yes \
     -o UserKnownHostsFile=/home/sandbox/.ssh/known_hosts \
     ubuntu@192.168.1.50 'hostname && id -un'
   ```

   出现确认提示时，先核对指纹。只有与目标主机上显示的指纹一致时，才输入 `yes`。

2. 验证能否免密登录。

   ```bash
   ssh -i /home/sandbox/.ssh/id_ed25519 \
     -o IdentitiesOnly=yes \
     -o BatchMode=yes \
     -o StrictHostKeyChecking=yes \
     -o UserKnownHostsFile=/home/sandbox/.ssh/known_hosts \
     -o ConnectTimeout=10 \
     ubuntu@192.168.1.50 'hostname && id -un'
   ```

   命令应直接返回目标主机名和账号信息，无需输入密码。如果自动验证失败，`BatchMode=yes` 会让命令直接报错，避免任务停在密码输入提示处。

3. 输入 `exit` 退出沙盒，返回 Hermes 网页终端。

## 让 Hermes 检查磁盘空间

配置好 SSH 连接后，你就可以在对话中让 Hermes 检查磁盘空间。下面以检查服务器是否有足够的空间备份照片为例。

1. 在 Hermes Agent 中打开浏览器对话或[终端对话](hermes.md#方式二-在终端中对话)。
2. 发送以下提示词。请将用户名、IP 地址和备份大小替换为实际值。

   ```text
   我想把 20 GB 的照片备份到 ubuntu@192.168.1.50 的主目录，空间够吗？
   请通过 SSH 连接，只运行 `df -h ~` 检查剩余空间。
   ```

3. 将回复中的可用空间与要备份的文件大小进行比较。

:::details 比较两台主机的磁盘空间（可选）
1. 在第二台主机上[添加公钥](#authorize-ssh-key)。
2. [进入沙盒](#prepare-the-connection)，[验证与第二台主机的 SSH 连接](#check-ssh-connection)。
3. 在同一个对话中发送以下提示词。请替换两台主机的用户名和 IP 地址。如果两台主机使用不同的密钥，请同时提供两把密钥的路径。

   ```text
   我想备份照片，ubuntu@192.168.1.50 和 olares@192.168.1.60 哪台服务器的剩余空间更多？
   请通过 SSH 分别连接这两台服务器，只运行 `df -h ~` 检查各自主目录的剩余空间。
   ```

4. 比较回复中两台主机的可用空间。
:::

对于其他任务，请说明要运行哪些命令或脚本，以及执行顺序。如果要运行脚本，请注明脚本存放在哪台主机上，并提供脚本路径。

:::info 远端 sudo 权限
Hermes 在目标主机上的操作权限取决于 SSH 登录账号。对于需要提权的命令，可以让 Hermes 使用 `sudo -n`。该账号必须有权执行相应命令。如果需要输入密码，`sudo -n` 会直接报错，不会等待输入。不要在提示词中填写 sudo 密码。
:::

## 可选：使用已有私钥 {#existing-ssh-key}

你也可以使用已有的私钥，包括 PEM 格式的密钥。SSH 不要求文件名以 `.pem` 结尾。要让 Hermes 自动执行任务，请确保它能使用密钥登录，无需手动输入密钥口令。

1. 打开[沙盒终端](#prepare-the-connection)，在应用的持久化数据目录中创建 SSH 目录。

   ```bash
   mkdir -p /home/sandbox/.ssh
   chmod 700 /home/sandbox/.ssh
   ```

2. 在文件管理器中打开**数据** > **hermesagent2** > **sandbox**，显示隐藏文件，然后将私钥上传到 `.ssh` 目录，命名为 `lan-host.pem`。不要把私钥粘贴到对话里。

3. 在沙盒中设置私钥的访问权限，并查看对应的公钥。

   ```bash
   chmod 600 /home/sandbox/.ssh/lan-host.pem
   ssh-keygen -y -f /home/sandbox/.ssh/lan-host.pem
   ```

4. 如果目标账号尚未授权此密钥，复制输出的公钥，按照[在目标主机上添加公钥](#authorize-ssh-key)中的步骤完成授权。

5. 按照[验证 SSH 连接](#check-ssh-connection)中的步骤检查连接，将命令中的 `/home/sandbox/.ssh/id_ed25519` 替换为 `/home/sandbox/.ssh/lan-host.pem`。在对话中告诉 Hermes 使用 `/home/sandbox/.ssh/lan-host.pem` 建立 SSH 连接。

## 可选：使用密码手动登录

如果目标主机允许密码登录，你可以手动输入密码建立 SSH 连接。如果已配置密钥登录，让 Hermes 执行任务前无需再手动登录。

1. 在 Hermes 网页终端中[连接沙盒](#prepare-the-connection)。

2. 在应用的持久化数据目录中创建 SSH 目录，然后连接目标主机。

   ```bash
   mkdir -p /home/sandbox/.ssh
   chmod 700 /home/sandbox/.ssh
   ssh -o PubkeyAuthentication=no \
     -o PreferredAuthentications=password,keyboard-interactive \
     -o UserKnownHostsFile=/home/sandbox/.ssh/known_hosts \
     ubuntu@192.168.1.50
   ```

   如果使用其他 SSH 端口，请加上 `-p PORT` 并将 `PORT` 替换为实际端口号。首次连接时，先向目标主机管理员核对主机指纹，确认一致后再输入 `yes`。

3. 出现 `ubuntu@192.168.1.50's password:` 提示时，输入远端账号的密码并按 **Enter**。输入内容不会显示。登录成功后，可以执行该账号有权限运行的命令。输入 `exit` 退出远端会话，再输入一次 `exit` 退出沙盒。

标准 SSH 命令无法在后台任务中自动输入密码。需要让 Hermes 独立执行任务时，请使用密钥登录。不要将密码写入命令、脚本或聊天提示词。

## 常见连接问题

| 现象 | 检查方法 |
|:---|:---|
| 连接超时或被拒绝 | 检查 IP、SSH 端口、服务状态、防火墙，以及 Olares 到目标主机的网络路由。开启 Olares 应用入口不能解决出站 SSH 的连通性问题。 |
| 编辑 `~/.ssh/authorized_keys` 时提示 `Permission denied` | 在目标主机上运行 `ls -l ~/.ssh/authorized_keys` 查看文件所有者。如果所有者为 `root`，请管理员添加公钥。 |
| `Permission denied (publickey)` | 核对远端用户名、该账号 `authorized_keys` 中的公钥和私钥路径。私钥权限应为 `600`，`.ssh` 目录权限应为 `700`。 |
| `Host key verification failed` | 使用同一个 `known_hosts` 路径手动完成首次连接。如果已保存的指纹发生变化，先在目标主机上确认原因，再更新记录，不要关闭指纹校验。 |
| `sudo: a password is required` | 当前账号执行该命令时需要输入密码。改用账号有权执行的只读命令，或请目标主机管理员配置所需权限。 |

## 了解更多

- [在 Olares 上使用 Hermes Agent](hermes.md)：与 Hermes 对话，并将它接入其他应用。
- [使用 Hermes Agent 管理 Olares](hermes-olares-skills.md)：通过内置的 Olares 技能，在对话中管理你的 Olares 设备。
