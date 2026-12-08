---
outline: [2, 3]
description: 了解如何使用 NVMe M.2 SSD 扩展 Olares One 的存储空间。
head:
  - - meta
    - name: keywords
      content: Olares One, NVMe SSD, 扩展存储, LVM, olares-cli
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../one/expand-storage-internal-ssd.md)为准。
:::

# 使用 NVMe M.2 SSD 扩展存储 <Badge type="tip" text="15 min" />

如果你在 Olares One 中安装了第二块内置 NVMe SSD，可以使用 `olares-cli` 将其合并到主系统存储中。

外接硬盘通常挂载为独立文件夹，本指南则使用逻辑卷管理（LVM）将第二块 SSD 加入 Olares OS 的存储空间。

如果你想在第二块 SSD 上安装 Windows，请参阅[双系统安装指南](./dual-boot-dual-drive.md)。

## 开始之前
:::warning 一次性不可逆操作
- 第二块 SSD 上的所有数据都会被清除。继续前，请备份其中需要保留的文件。
- 这是一次性操作。SSD 将成为系统卷的组成部分，之后无法轻易分离。
- 如果在扩展后物理拆除此 SSD，Olares 文件系统将不完整，导致操作系统崩溃或无法启动。你需要手动重新安装 Olares OS。
  :::

Olares One 主板包含两个 PCIe SSD 插槽：
* PCIe 5.0 插槽：预装的 2TB 系统 SSD 占用。
* PCIe 4.0 插槽：可用于扩展。

你可以使用 PCIe 4.0 插槽扩展当前的系统存储。

## 前提条件
**硬件**
- Olares One 已完成设置并正在运行。
- 第二块 NVMe M.2 SSD 已物理安装在 Olares One 中。

**SSH 访问**
- [SSH 访问 Olares One](access-terminal-ssh.md)。

**经验**
- 熟悉基本的终端命令和命令行界面 (CLI)。

## 步骤 1：识别未挂载的硬盘

1. [通过 SSH 连接到 Olares One](access-terminal-ssh.md)。

2. 列出硬盘、逻辑卷和挂载点：

   ```bash
   lsblk -o NAME,SIZE,TYPE,MOUNTPOINTS | grep -v loop
   ```

3. 根据容量和挂载点识别新 SSD。

   下文示例使用一块系统盘和一块空白 SSD。系统盘的 `olares-vg` 卷组中有独立的 `root`、`swap` 和 `data` 逻辑卷。盘名和容量仅供说明，请以本机输出为准。

   ```text
   NAME                  SIZE TYPE MOUNTPOINTS
   nvme0n1               1.9T disk
   nvme1n1               1.9T disk
   ├─nvme1n1p1           512M part /boot/efi
   └─nvme1n1p2           1.9T part
     ├─olares--vg-root   100G lvm  /
     ├─olares--vg-swap     1G lvm  [SWAP]
     └─olares--vg-data   1.8T lvm  /olares
                                 /var
   ```

   示例中的 `nvme1n1` 是系统盘，`root` 卷挂载在 `/`，`data` 卷用于 `/olares` 和 `/var`。`nvme0n1` 是新 SSD，没有分区和挂载点。

## 步骤 2：扩展系统存储

1. 确认 Olares 将新 SSD 识别为未挂载的硬盘：

   ```bash
   olares-cli disk list-unmounted
   ```

2. 运行扩容命令：

   ```bash
   sudo olares-cli disk extend
   ```

3. 输入 `YES` 前，核对选中的设备路径和逻辑卷。请确认设备路径与步骤 1 中识别出的新 SSD 一致。

   对于 `olares-vg` 卷组，命令会优先选择 `data` 逻辑卷，没有 `data` 时才选择 `root`。按照本例的布局，选中的逻辑卷应为 `data`。

   没有分区的 SSD 会显示 `NOTICE` 提示。如果 SSD 已有分区，命令会先警告所有数据将被清除，确认后再删除分区。

   以下是本例空白 SSD 的扩容输出示例，已省略时间戳：

   ```text
   Selected volume group to extend: olares-vg
   Selected logical volume to extend: data
   Selected unmounted device to use: /dev/nvme0n1
   Extending logical volume data in volume group olares-vg using device /dev/nvme0n1
   NOTICE: Extending LVM will begin on device /dev/nvme0n1
   Type 'YES' to continue, CTRL+C to abort: YES
   Creating partition on device /dev/nvme0n1...
   Creating physical volume on device /dev/nvme0n1...
   Extending volume group olares-vg with logic volume data on  device /dev/nvme0n1...
   Disk extension completed successfully.

   id  LV    VG         LSize    Mountpoints
   1   data  olares-vg  <3.63t   /var,/olares
   2   root  olares-vg  100.00g  /
   3   swap  olares-vg  1.00g
   ```

## 步骤 3：验证扩展

可以在 Dashboard 中查看容量变化，也可以通过命令行检查。

<tabs>
<template #Via-Dashboard-(UI)>

1. 打开 Dashboard。
2. 检查 Disk 部分，确认存储容量已增加。

   ![在 Dashboard 中检查磁盘容量](/images/manual/tutorials/expand-dashboard-disk.png#bordered)
</template>

<template #Via-command-line>

1. 检查 `/olares` 所在的文件系统：

   ```bash
   df -h --output=source,size,target /olares
   ```

   本例中，扩容后的 `data` 卷输出示例如下：

   ```text
   Filesystem                 Size Mounted on
   /dev/mapper/olares--vg-data  3.6T /olares
   ```

   `Size` 应比扩容前增大，具体数值取决于 SSD 容量和文件系统开销。

2. 检查逻辑卷与硬盘的关系：

   ```bash
   lsblk -o NAME,SIZE,TYPE,MOUNTPOINTS | grep -v loop
   ```

   示例输出：

   ```text
   NAME                  SIZE TYPE MOUNTPOINTS
   nvme0n1               1.9T disk
   └─nvme0n1p1           1.9T part
     └─olares--vg-data   3.6T lvm  /olares
                                 /var
   nvme1n1               1.9T disk
   ├─nvme1n1p1           512M part /boot/efi
   └─nvme1n1p2           1.9T part
     ├─olares--vg-root   100G lvm  /
     ├─olares--vg-swap     1G lvm  [SWAP]
     └─olares--vg-data   3.6T lvm  /olares
                                 /var
   ```

   两块 SSD 下都显示 `olares--vg-data`，表示同一个逻辑卷跨越了两块硬盘。这两项显示的是同一份容量。`root` 和 `swap` 卷仍位于原系统盘上。

</template>
</tabs>


## 相关资源
- [通过 USB 设备扩展存储](expand-storage-usb-drive.md)
- [使用外接 SSD 扩展存储](expand-storage-external-ssd.md)
