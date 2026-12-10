---
description: Set up Olares One for the first time. Connect the hardware, install LarePass, create an account, activate the system, and log in.
head:
  - - meta
    - name: keywords
      content: Olares, Olares One, first boot, initial setup, first time use
---

# First boot 

Use LarePass on your phone to set up Olares One, then sign in to Olares Desktop from a browser on your computer or tablet.

## Setup overview

- You do not need to connect a monitor, keyboard, or mouse to Olares One. Complete the initial setup from your phone.
- Use LarePass for initial setup, authentication, and remote access management.

## Prerequisites

- An iOS or Android phone for the LarePass app.
- A computer or tablet with a web browser.
- A local network with internet access for installation and activation.
- An Ethernet cable if you plan to use a wired connection.

## Step 1: Power on and install LarePass

1. Connect Olares One to power and turn it on. The status LED turns solid white.
2. Connect your phone to the network you will use for Olares One.
3. Search for "LarePass" in the Apple App Store or Google Play Store. Install and open the app on your phone.
4. Follow the on-screen instructions to create your Olares ID.

   ![Create Olares ID](/images/one/create-olares-id.png#bordered){width=90%}

## Step 2: Connect Olares One

Connect Olares One to the same network as your phone. Choose Ethernet (recommended) or Wi-Fi below.

<tabs>
<template #Set-up-via-wired-LAN>

1. Connect Olares One to your router with an Ethernet cable.
2. In the LarePass app, tap **Discover nearby Olares**.
   ![Discover nearby Olares](/images/one/discover-nearby-olares.png#bordered){width=90%}  

3. Select your Olares One from the list of available devices.
</template>

<template #Set-up-via-Wi-Fi-(Bluetooth)>
LarePass uses Bluetooth to set up the Wi-Fi connection.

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
1. On your computer or tablet, open a browser and go to the Desktop URL you saved in Step 3.
2. On the login page, enter your login password.
3. You will be prompted to complete two-factor verification. Open LarePass to approve the login request, or manually enter the 6-digit verification code displayed in the app.
   ::: info
   The verification code is time-sensitive. Ensure you enter it before it expires.
   :::

## Next steps
With setup complete, back up your recovery phrase and reset the SSH password. You can also enable LarePass VPN for remote access.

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
