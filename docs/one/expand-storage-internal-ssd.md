---
outline: [2, 3]
description: Learn how to expand storage on Olares One using an NVMe M.2 SSD.
head:
  - - meta
    - name: keywords
      content: Olares One, NVMe SSD, expand storage, LVM, olares-cli
---

# Expand storage with an NVMe M.2 SSD <Badge type="tip" text="15 min" />

If you have installed a secondary internal NVMe SSD in your Olares One, you can merge it into the main system storage using the `olares-cli`.

Unlike external drives which are mounted as separate folders, this method uses Logical Volume Management (LVM) to extend Olares OS storage.

To use the second SSD for Windows instead, follow the [dual-boot guide](./dual-boot-dual-drive.md).

## Before you begin
:::warning One-time irreversible operation
- All data on the secondary SSD will be erased. Back up any files on it before continuing.
- This is a one-time operation. The SSD becomes an integral part of the system volume and cannot be easily separated later.
- If you physically uninstall this SSD after extension, the Olares file system will be incomplete, causing the OS to crash or fail to boot. You will need to manually reinstall Olares OS.
  :::

The Olares One motherboard includes two PCIe SSD slots:
* PCIe 5.0 slot: Occupied by the preinstalled 2TB system SSD.
* PCIe 4.0 slot: Available for expansion.

You can use the PCIe 4.0 slot to expand your current system storage.

## Prerequisites
**Hardware**
- Your Olares One is set up and running.
- A secondary NVMe M.2 SSD is physically installed in Olares One.

**SSH access**
- [SSH access to Olares One](access-terminal-ssh.md).

**Experience**
- Basic familiarity with terminal commands and the command-line interface (CLI).

## Step 1: Identify the unmounted disk

1. [Connect to your Olares One via SSH](access-terminal-ssh.md).

2. List the disks, logical volumes, and mount points:

   ```bash
   lsblk -o NAME,SIZE,TYPE,MOUNTPOINTS | grep -v loop
   ```

3. Identify the new SSD by its size and lack of mount points.

   The examples below use a system disk with separate `root`, `swap`, and `data` logical volumes in `olares-vg`, plus a blank second SSD. Device names and capacities are illustrative and may differ on your device.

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

   Here, `nvme1n1` is the system disk. Its `root` volume is mounted at `/`, and its `data` volume supplies `/olares` and `/var`. `nvme0n1` is the new SSD with no partitions or mount points.

## Step 2: Extend system storage

1. Check that Olares recognizes the new SSD as unmounted:

   ```bash
   olares-cli disk list-unmounted
   ```

2. Run the extension command:

   ```bash
   sudo olares-cli disk extend
   ```

3. Check the selected device path and logical volume before typing `YES`. Confirm that the device path matches the new SSD identified in Step 1.

   In `olares-vg`, the command selects `data` when that logical volume exists. If `data` is absent, it falls back to `root`. For the layout shown here, the selected logical volume should be `data`.

   An SSD with no partitions produces a `NOTICE` prompt. If the SSD has existing partitions, the prompt warns that all data will be destroyed before those partitions are removed.

   Example output for the blank SSD shown above, with timestamps omitted:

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

## Step 3: Verify the extension

Check the increased storage capacity in Dashboard or from the command line.

<tabs>
<template #Via-Dashboard-(UI)>

1. Open Dashboard.
2. Check the Disk section to confirm that storage capacity has increased.

   ![Check disk volume in Dashboard](/images/manual/tutorials/expand-dashboard-disk.png#bordered)
</template>

<template #Via-command-line>

1. Check the filesystem that supplies `/olares`:

   ```bash
   df -h --output=source,size,target /olares
   ```

   Illustrative output for the expanded `data` volume in this example:

   ```text
   Filesystem                 Size Mounted on
   /dev/mapper/olares--vg-data  3.6T /olares
   ```

   `Size` should have increased from the original filesystem capacity. The exact value depends on the SSD capacities and filesystem overhead.

2. Check how the logical volume spans the disks:

   ```bash
   lsblk -o NAME,SIZE,TYPE,MOUNTPOINTS | grep -v loop
   ```

   Example output:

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

   `olares--vg-data` appears under both SSDs because one logical volume now spans both disks. Both entries show the same volume and capacity. The `root` and `swap` volumes remain on the original system disk.

</template>
</tabs>


## Resources
- [Expand storage via USB devices](expand-storage-usb-drive.md)
- [Expand storage using external SSD](expand-storage-external-ssd.md)
