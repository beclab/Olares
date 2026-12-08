---
description: Set up Olares One for the first time. Connect the hardware, install LarePass, create an account, activate the system, and log in.
head:
  - - meta
    - name: keywords
      content: Olares, Olares One, first boot, initial setup, first time use
---

# First boot 

This guide walks you through setting up your Olares One for the first time.

## Setup overview
- Connect Olares One to power and your network, then use LarePass on your phone to install and activate Olares OS. No monitor, keyboard, or mouse needs to be connected to Olares One for setup.
- After activation, open your Olares Desktop URL in a browser on your computer or tablet. This is where you launch apps, manage files, and change settings. The apps run on Olares One.
- Keep LarePass on your phone to approve sign-ins and manage your Olares ID.

## Prerequisites

Have the following ready:

- Olares One connected to power.
- An iOS or Android phone for setup with LarePass.
- A computer or tablet with a web browser to access Olares Desktop.
- A local network with internet access. Connect your phone to this network as well.

For setup, we recommend connecting Olares One to your router with an Ethernet cable. If you use Wi-Fi, LarePass can configure the connection over Bluetooth.

## Step 1: Power on and install LarePass
1. Power on Olares One. The status LED turns solid white, indicating the device is powered on.
2. Search for "LarePass" in the Apple App Store or Google Play Store. Install and open the app on your mobile device.
3. Follow the on-screen instructions to create your Olares ID. This unique identifier acts as your username across the entire Olares ecosystem.
   ![Create Olares ID](/images/one/create-olares-id.png#bordered){width=90%}

## Step 2: Connect Olares One
Once your ID is ready, you need to discover and link your Olares One.

<tabs>
<template #Set-up-via-wired-LAN>

1.  Ensure your Olares One is connected to your router via Ethernet.
2. In the LarePass app, tap **Discover nearby Olares**.
   ![Discover nearby Olares](/images/one/discover-nearby-olares.png#bordered){width=90%}  

3.  Select your Olares One from the list of available devices.
</template>

<template #Set-up-via-Wi-Fi-(Bluetooth)>
If wired access is not available, use Bluetooth to configure Wi-Fi credentials.

1. In the LarePass app, tap **Discover nearby Olares**.
2. Tap **Bluetooth network setup** at the bottom.
3. Select your device from the Bluetooth list and tap **Network setup**. 
4. Follow the prompts to connect Olares One to the Wi-Fi network your phone is currently using.
5. Once connected, return to the main screen and tap **Discover nearby Olares** again to find your device.

</template>
</tabs>

## Step 3: Install & activate Olares OS

1. In the LarePass app, on the device you just found, tap **Install now**.
2. When installation finishes, tap **Activate now** to initialize the system.
3. Select a reverse proxy node that is closest to your location and tap **Confirm**. The reverse proxy node acts as a secure gateway for remote access. Choosing the nearest node ensures the fastest connection speed and best stability.
4. Select the language for Olares. Olares supports English, Simplified Chinese, German, Spanish, Italian, French, and Japanese.
   :::info
   This selection does not change the language of the LarePass app. The remaining activation steps stay in the current LarePass language. After activation, Olares Desktop uses the language selected here.
   :::
5. Set the login password for Olares.
6. Copy or note down your personal desktop URL. You need this URL to access your Olares services.

    ![Obtain URL](/images/one/obtain-url.png#bordered)

7. Tap **Got it** to close the prompt.

## Step 4: Login to Olares Desktop
1. Open a web browser on your computer and go to your desktop URL.
2. On the login page, enter your login password.
3. You will be prompted to complete two-factor verification. Open LarePass to approve the login request, or manually enter the 6-digit verification code displayed in the app.
   ::: info
   The verification code is time-sensitive. Ensure you enter it before it expires.
   :::

## Next steps
Congratulations! Your Olares One is set up and active. It is strongly recommended to complete the following steps to secure your account and optimize your experience.

### Back up mnemonic phrase
:::warning Security warning
You are responsible for your security. Never share this phrase. If you lose these 12 words, you will permanently lose access to your Olares ID and all data stored in your Vault.
:::
Your Olares ID is secured by a unique 12-word mnemonic phrase. This phrase is the sole method to recover your account if you lose your phone or need to log in on a new device.

1. Open the LarePass app and go to **Settings** > **Safety**.
2. Tap **Mnemonic phrase** and verify your identity.
3. Tap **Click to view**.
4. Enter the local password as prompted.
5. Write the 12 words onto the **Recovery Sheet**, and then store the sheet in a secure, offline location.

### Reset SSH password

<!--@include: ./reusables-reset-ssh.md#reset-ssh-upon-activation-->

For instructions on how to SSH into Olares One, see [Connect to Olares One via SSH](access-terminal-ssh.md).

### Access Olares services securely
For secure remote access without complex network configuration, it is recommended to enable the LarePass VPN.

See [Access Olares services securely using LarePass VPN](access-olares-via-vpn.md).

### Explore
Olares OS comes with pre-installed system apps. You can also browse the **Market** to download additional applications that best suit your needs.

You can continue browsing this documentation to discover more use cases and advanced configuration scenarios.

## FAQs

<!--@include: ../manual/help/olares.md#faq-why-olares-id-->

## Resources
- [Access Olares on your local network](access-olares-via-local-domain.md)
- [Olares ID](../developer/concepts/olares-id.md)
- [Back up mnemonic phrase](../manual/larepass/back-up-mnemonics.md)
