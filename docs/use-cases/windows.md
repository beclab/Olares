---
outline: [2, 4]
description: Install and run a Windows VM on Olares. Set credentials, connect with browser VNC or Remote Desktop (RDP), and transfer files between systems.
head:
  - - meta
    - name: keywords
      content: Olares, Windows VM, run Windows on Olares, Windows virtual machine, self-hosted Windows, Windows RDP, Windows VM on Olares, Windows ARM64
---

# Run a Windows VM on your Olares device

Olares lets you run a full Windows virtual machine directly on your device, giving you a personal, always-available Windows environment accessible from macOS, Windows, or Linux.

:::info System capabilities
- Olares supports running essential Windows applications. 
- By default, the Windows VM uses CPU-based virtualization and virtual display output.
- Intel integrated GPU support is available only on supported hardware. On Olares One, the required GPU configuration is included by default, so no host setup is needed. On self-hosted devices, it requires additional host configuration. See [Enable Intel integrated GPU passthrough for Windows VM](./windows-intel-gpu-passthrough.md).
- Audio output is only supported when connected via Remote Desktop (RDP).
:::

This guide walks you through installing the Windows VM, enabling secure networking, and connecting using Remote Desktop for the best experience.

## Learning objectives

By the end of this tutorial, you will learn how to:
- Install and set up the Windows VM on your Olares device.
- Access the Windows VM using the browser-based VNC viewer or Microsoft Remote Desktop (RDP).
- Change your Windows login password from inside the VM.
- Transfer files seamlessly between your computer and the Windows VM.

## Install and configure Windows VM

Windows is available as an app in the Olares Market.

### Install Windows on an ARM64 device

On an ARM64 device with KVM support, install **Windows ARM64** from Market. Make sure you can allocate at least 4 CPU cores, 6 GiB of memory, and 128 GiB of disk space. The Intel GPU passthrough instructions don't apply to ARM64.

1. In `VERSION`, select an ARM64 image such as **Windows 11 Pro**. Set `USERNAME` and `PASSWORD`, then configure `RAM_SIZE`, `CPU_CORES`, and `DISK_SIZE` for your device.
2. Open this instance from Launchpad to follow the installation in the browser's VNC viewer. Sign in to Windows with the credentials you set.
3. For Remote Desktop, skip to [Access the Windows VM](#access-the-windows-vm). Select your **Windows ARM64** instance in **Settings** > **Applications** and check **Permissions** > **ACLs**. The [Windows ARM64 RDP guide](https://github.com/dockur/windows-arm#how-do-i-connect-using-rdp) uses port `3389`. On Olares, enter the port assigned to your instance in the client.

### Install Windows
1. Open the Market, and search for "Windows".
2. Click **Get**, then click **Install**.
   ![Install Windows](/images/manual/use-cases/win-install1.png#bordered)

3. When prompted, set environment variables:
    - **USERNAME:** Create a username for accessing Windows.
    - **PASSWORD:** Set the corresponding password.
    - **VERSION:** Select your preferred Windows version from the dropdown list.
    - **DISK_SIZE:** Allocate disk space for Windows.

    ![Set environment variables](/images/manual/use-cases/win-set-env-var1.png#bordered){width=70%}

4. Wait a few minutes for the installation and initialization to complete.

### Set up Windows

Once the installation is finished, open Windows from Launchpad to start the VM for the first time.

Olares will automatically download and install the system image of the corresponding Windows version. This may take several minutes depending on your network speed.

![Download Windows 11](/images/manual/use-cases/win-downloading-win11.png#bordered)
## Access the Windows VM

You can access your VM in two ways: 
- [**Browser:**](#method-1-access-from-the-browser-vnc) for setup and quick tasks
- [**Remote Desktop:**](#method-2-access-using-a-remote-desktop-client-rdp) for the best daily experience

### Method 1: Access from the browser (VNC)

Open the Windows app from Launchpad to launch the VM directly in your browser using VNC.
::: info
VNC (Virtual Network Computing) provides immediate, clientless access without requiring any additional software. It is ideal for initial setup, troubleshooting, or emergency access when you cannot use RDP. However, it can feel less responsive and lacks advanced features like audio redirection and high-performance graphics.
:::
### Method 2: Access using a Remote Desktop Client (RDP)
RDP (Remote Desktop Protocol) provides a much smoother, native-like experience with better performance, audio support, and seamless file transfer.

#### Locate port number for Windows
:::warning Multiple Windows instances
Each Windows instance uses a unique port. If you have cloned the Windows app, ensure you check the **ACLs** section for the specific instance you want to access.
:::
1. Open Settings, and navigate to **Application** > **Windows**.
2. Under **Permissions**, click **ACLs**.
3. Note the port number listed in the **Port** column. You will need this for the connection step.
   ![Locate port number](/images/manual/use-cases/win-port-number.png#bordered){width=90%}

#### Connect to Windows via RDP
:::info
The following steps show the macOS interface, but the workflow is similar on all platforms.
:::
1. [Enable VPN on LarePass](../manual/larepass/private-network.md#enable-vpn-on-larepass) on your device.

    When the VPN connection status shows **P2P**, or **Intranet**, the secure network is active and ready for remote access.

2. Install the Remote Desktop client.
   - **Windows:** No installation needed.
   - **macOS / iOS:** Download [Windows App from the App Store](https://apps.apple.com/us/app/windows-app/id1295203466).
   - **Android:** Download [Windows App from Google Play](https://play.google.com/store/apps/details?id=com.microsoft.rdc.androidx).

3. Open Windows from the Launchpad in your browser. Copy the domain from the address bar (exclude `https://` and any text after the domain).
   ![Domain address](/images/manual/use-cases/win-url.png#bordered)

4. Add your Windows VM as an RDP connection. 

    a. Open the Windows App on your device.

    b. Click the **＋** icon and select **Add PC**.

    c. In **PC name**, enter the domain you get from the previous step, followed by a colon and the port number.

      For example, if your URL is `https://0f4137ed.<username>.olares.com`, and the port is `47374`, enter:
      ```
      0f4137ed.<username>.olares.com:47374
      ```

   ![Add PC](/images/manual/use-cases/win-add-pc1.png#bordered)

    d. Click **Add**.

5. Connect to the Windows VM.

   a. Double-click your saved PC entry, or click **⋯** and choose **Connect**.
   ![Connect to PC](/images/manual/use-cases/win-connect-device1.png#bordered)
        
   b. When prompted, enter the **Username** and **Password** you created earlier.
   ![Log in to PC](/images/manual/use-cases/win-log-in1.png#bordered)

   c. If a security warning appears, click **Continue**.
   ![Continue to log in](/images/manual/use-cases/win-confirm-connect1.png#bordered)

You are now connected to your Windows VM via RDP.
![Windows VM](/images/manual/use-cases/win-vm-interface.png#bordered)

## Optional: Change your Windows login password

You can update your Windows login password directly from inside the VM:
1. Click the search bar in the Windows taskbar and type "password".  
2. Select **Change your password**.  
    ![Change your password](/images/manual/use-cases/win-change-pw.png#bordered)
3. Click **Change** to set your new password.
    ![Set new password](/images/manual/use-cases/win-set-pw.png#bordered)

## Transfer files between your computer and Windows

RDP supports clipboard-based file transfers.

You can: 
- Copy any file on your Mac or PC.
- Paste it directly into the Windows VM.

The file appears immediately in Windows and is ready to use.

## Disconnect from the Windows VM

To end your RDP session, simply close the RDP window.

The Windows VM continues running on your Olares device and is always ready for you to reconnect.

## FAQ

### The Windows VM shows a blank screen or no desktop

The browser may have suspended the VNC connection due to inactivity to conserve system resources.  
    ![Reconnect VM](/images/manual/use-cases/win-vnc-reconnect.png#bordered)

Click **Connect** to restore the session.

### Windows system image download fails

If the Windows system image fails to download during setup:

- Wait a short while, then restart the application:
    1. Open Control Hub from the Launchpad.
    2. Select the windows project.
    3. Under **Deployment**, click windows.
    4. Click **Restart**.
    ![Restart VM](/images/manual/use-cases/win-restart.png#bordered)

  After the restart, the system image download will automatically retry.
- If repeated failures occur, your IP may have been temporarily blocked by Microsoft due to multiple download attempts in a short period.  
  Wait **24 hours**, then restart or reinstall the application and try again.
- If the issue persists, please contact us for assistance.

### Can I install other Windows versions or languages?

Currently, the following Windows version are supported:
- Windows 11 Pro
- Windows 11 LTSC
- Windows 11 Enterprise
- Windows 10 Pro
- Windows 10 LTSC
- Windows 10 Enterprise
- Windows 8.1 Enterprise
- Windows 7 Ultimate
- Windows Vista Ultimate
- Windows 2000 Professional
- Windows Server 2025
- Windows Server 2022
- Windows Server 2019
- Windows Server 2016
- Windows Server 2012
- Windows Server 2008
- Windows Server 2003

After Windows installation, you can change the display language using the standard Windows language settings.

## Learn more

- [Enable Intel integrated GPU passthrough for Windows VM](./windows-intel-gpu-passthrough.md)
- [Run a macOS VM on your Olares device](./macos.md)
- [Run Linux VMs with QEMU Server](qemu.md): Create Linux servers and manage them through SSH or a browser console.
