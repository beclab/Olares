---
outline: [2, 3]
description: Host a persistent Valheim world on Olares, invite friends over a local network, VPN, or crossplay, and schedule world backups.
head:
  - - meta
    - name: keywords
      content: "Olares, Valheim, dedicated server, multiplayer, crossplay, world backups"
app_version: "1.0.6"
doc_version: "1.1"
doc_updated: "2026-12-07"
---

# Host a Valheim world for friends on Olares

With Valheim Server running on Olares, friends can play in the same world even when the person who set it up is offline. Players join from Valheim. The host uses the Valheim Console in Launchpad to manage the server. A standard server supports up to 10 players at once.

## Learning objectives

- Create a password-protected world and find the address or join code to share.
- Schedule world backups and restarts around your group's play times.
- Give a player permission to moderate the server.

## Prerequisites

- An amd64 Olares device running Olares 1.12.7 or later, with internet access to download the dedicated server from Steam.
- A copy of Valheim on each player's device.

## Install the server

1. Open Market and search for "Valheim Server".
2. Click **Get**, then **Install**. For a private Steam world, keep **SERVER_PUBLIC** and **CROSSPLAY** set to `false`. Set these fields before confirming installation:

   | Field | What to enter |
   | --- | --- |
   | **SERVER_NAME** | A name players will recognize. |
   | **WORLD_NAME** | Keep `Dedicated` or choose a save name. This field is set at installation. |
   | **SERVER_PASS** | A password of at least five characters. Avoid whitespace and double quotes. The password must not appear in the server name. Share it privately with your players. |

3. Allow the first Steam download and world generation to finish. In Control Hub, open the Valheim workload's `valheim` container logs. Wait for `Game server connected` before inviting players.

## Invite players

Keep Valheim Console private. Olares sign-in protects the terminal where you manage the server. Friends join from the game using the server address or join code, then enter the Valheim server password.

Keep Crossplay off for direct Steam connections. To invite Xbox or Microsoft Store players, use the join-code method.

### Join from the same LAN

1. On a native Linux Olares device connected by Ethernet, go to **Settings** > **Network** > **Overlay gateway**. Have a super admin turn on the gateway, then enable it for Valheim Server and wait for the app to restart. See [Manage overlay gateway](../manual/olares/settings/overlay-gateway.md).
2. Copy the address next to **Valheim**, including port `2456`. **Valheim Query** on `2457` is for Steam server queries.
3. In Valheim, open **Join Game**, choose the option to add a server by IP, and enter the address, for example `192.168.1.100:2456`. Enter the server password when prompted.

### Join remotely with LarePass VPN

Use this method only when the player's computer already has authorized VPN access to the Olares hosting the server. Enabling LarePass VPN for another Olares does not grant access to this server. Friends without that access can [join with a crossplay code](#join-with-a-crossplay-code).

1. On the computer running Valheim, sign in to LarePass with the account authorized to access the host's Olares, then enable [LarePass VPN](../manual/get-started/local-access.md#using-larepass-vpn).
2. As the host, open **Settings** > **Applications** > **Valheim Server** and copy the app URL shown there. Under **Export ports**, find the Valheim game port. Share the hostname from the URL followed by the exported port. For example, if Settings shows `https://02ad7d92.xx.olares.com` and the game port is `48456`, share `02ad7d92.xx.olares.com:48456`.
3. Add that address by IP in **Join Game** and enter the server password.

### Join with a crossplay code

1. Go to **Settings** > **Applications** > **Valheim Server**. Under **Environment variables**, click **Manage environment variables**.
2. Click the edit icon next to **CROSSPLAY**, select `true`, and click **Confirm**. Click **Apply**, then wait for the server to restart and register with PlayFab.
3. Open Valheim Console from Launchpad. Run `cat /config/join-code.txt` and share the current code and server password with your friends.
4. Ask your friends to open **Join Game** > **Add server** in Valheim, enter the join code, then enter the server password when prompted. Use the code even on the same LAN.

Players connect through the PlayFab relay. They can join without an Olares account or LarePass VPN. You can leave **SERVER_PUBLIC** set to `false` and leave your router’s port forwarding unchanged.

When players use a join code, the server connects to the PlayFab relay over the internet. This uses the host’s internet bandwidth even when everyone is on the same LAN. The [Olares Space traffic quota](../manual/space/manage-olares.md) applies only to traffic through its reverse proxy, so joining this way does not use that quota.

## Manage the world

### Schedule backups and restarts

Choose a backup and restart schedule that fits your group:

| Setting | Default | Other choices |
| --- | --- | --- |
| **BACKUPS_MAX_AGE** | Keep backups for 3 days | Enter a positive whole number of days. |
| **BACKUPS_CRON** | Every hour at 5 minutes past the hour | Every 6 hours or daily at 00:05. |
| **RESTART_CRON** | Daily at 05:10, when no players are online | Daily at 03:10, Mondays at 05:10, or disabled. |

1. Go to **Settings** > **Applications** > **Valheim Server**. Under **Environment variables**, click **Manage environment variables**.
2. Click the edit icon next to a setting, update its value, and click **Confirm**. Repeat for any other settings you want to change.
3. Click **Apply** and wait for the game server to restart. If an open console tab disconnects, open a new tab in Valheim Console.

Schedules follow the Olares user's time zone. Run `date` in Valheim Console to check the server clock. After a scheduled backup, open **Files** > **Data** > **valheim** > **backups** and look for a timestamped `worlds-*.zip`. The live world is under `Data/valheim/worlds_local`.

### Add a game administrator

1. Ask the player to press **F2** in Valheim and copy their full platform user ID, including the prefix and its original letter case.
2. In Valheim Console, append the ID to `/config/adminlist.txt`, one ID per line. This command prompts for the ID and preserves existing entries:

   ```bash
   if printf 'Platform user ID: ' && read -r player_id && [ -n "$player_id" ]; then
     grep -Fxq -- "$player_id" /config/adminlist.txt || printf '%s\n' "$player_id" >> /config/adminlist.txt
   fi
   ```

3. Wait 10–15 seconds for the server to read the updated list. No server restart is needed.
4. Ask the player to enable the developer console in Valheim's game settings, then press **F5** while in the world to open it. Run `banned` in this in-game console to check administrator access without changing anyone's status. If the console does not open, see the [official console setup instructions](https://www.valheimgame.com/support/how-to-enable-developer-mode/), which cover the `-console` launch option for different platforms.

See the [Valheim dedicated server guide](https://www.valheimgame.com/support/a-guide-to-dedicated-servers/) for the available moderation commands.
