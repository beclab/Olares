---
outline: deep
title: Automate media management with the *Arrs
description: Configure Sonarr, Radarr, Prowlarr, Bazarr, and qBittorrent on Olares to automate media downloads and library management.
head:
  - - meta
    - name: keywords
      content: Olares, *Arrs, *Arr, Starr, Starrs, Sonarr, Radarr, Prowlarr, Bazarr, qBittorrent, media server, self-hosted, Jackett, SickChill, Lidarr
app_version: "1.0.x"
doc_version: "1.3"
doc_updated: "2026-12-22"
---

# Manage your media library with the *Arrs ecosystem

The *Arrs family is a suite of open-source, self-hosted media managers. Sonarr manages TV shows, Radarr manages movies, Lidarr handles music, and Readarr organizes books. Prowlarr manages indexers for these applications, while Bazarr handles subtitle services.

By configuring connections between these tools, they communicate with each other to automatically search, download, and organize your media.

## Learning objectives

In this guide, you will learn how to:
- Install the *Arr applications.
- Get the internal entrance URL of the *Arr apps in Olares.
- Connect qBittorrent to Sonarr as a download client.
- Connect Prowlarr to Sonarr as an indexer manager.
- Connect Bazarr to Sonarr as a subtitle manager.

## Prerequisites

This guide focuses specifically on configuring the connections between the *Arr apps. It does not cover the complete setup or general usage of each individual app. 

Ensure you have properly configured the core settings of your media managers and download clients before connecting them.

## Upgrade notes

Starting with Olares V1.12.6, *Arr apps use internal entrance URLs instead of provider URLs. If you updated from an earlier version, check the [Update notes for *Arr apps](arrs-upgrade.md) and update the affected settings.

## Install the *Arr applications

Install the *Arr apps you need for your media stack. This tutorial uses Sonarr, Prowlarr, Bazarr, and qBittorrent.

1. Open Market and search for "Sonarr".

   ![Sonarr app in Market](/images/manual/use-cases/arrs-sonarr.png#bordered)

2. Click **Get**, and then click **Install**. Wait for the installation to finish.
3. Search for "Prowlarr" and install it.

   ![Prowlarr app in Market](/images/manual/use-cases/arrs-prowlarr.png#bordered)

4. Search for "Bazarr" and install it.

   ![Bazarr app in Market](/images/manual/use-cases/arrs-bazarr.png#bordered)

5. Search for "qBittorrent" and install it.

   ![qBittorrent app in Market](/images/manual/use-cases/arrs-qbittorrent.png#bordered)

## Complete the initial app settings

To secure your media server and prevent unauthorized access, you must configure administrator credentials for your applications upon their first launch if prompted. 

The following steps demonstrate the initial setup for Sonarr.

1. Open Sonarr from the Launchpad. The **Authentication Required** page appears.

   ![Sonarr initial settings upon first launch](/images/manual/use-cases/arrs-sonarr-ini-settings.png#bordered)

2. Select an authentication method:
   - **Basic (Browser Popup)**: To use your web browser's native login prompt, select this option. This method is often more compatible with automated password managers.
   - **Forms (Login Page)**: To use Sonarr's built-in, custom login interface for a more visually integrated experience, select this option.

3. In the **Authentication Required** list, keep the default selection **Enabled** to ensure maximum security. This option requires your username and password regardless of where you access the app from.
4. In the **Username** field, enter an admin username.
5. In the **Password** field, enter a secure password.
6. In the **Password Confirmation** field, type the same password again.
7. Click **Save**. You log in to Sonarr.

   ![Sonarr landing page](/images/manual/use-cases/arrs-sonarr-landing.png#bordered)

## Obtain the internal entrance URL

To connect the *Arr apps, you need the internal entrance URL of each app. The following steps show how to get it for Sonarr. Use the same method for Prowlarr, Bazarr, and your download client.

1. Open Olares Settings, and then go to **Applications** > **Sonarr** > **Entrances** > **Sonarr**.

   ![Sonarr entrance in Settings](/images/manual/use-cases/arrs-sonarr-entrance.png#bordered){width=75%}

2. Make sure the **Authentication level** is set to **Internal**.
3. Copy the **Endpoint** URL. For example `https://9691c178.alexmiles.olares.com`.

   ![Sonarr internal endpoint in Settings](/images/manual/use-cases/arrs-sonarr-endpoint1.png#bordered){width=75%}

## Connect a download client to a media manager

To download media, you must connect a download client like qBittorrent or Transmission to your media managers (Sonarr, Radarr, Lidarr, and Readarr).

The following steps demonstrate how to connect qBittorrent to Sonarr. You can apply the same process for other media managers.

1. Open Sonarr, click **Settings** from the left sidebar, and then select **Download Clients**.

   ![Sonarr Download Clients page](/images/manual/use-cases/arrs-sonarr-download-clients.png#bordered)

2. Click <span class="material-symbols-outlined">add_2</span>, and then scroll down to select **qBittorrent** to add a new client connection.
3. Specify the connection details as follows:

   ![Sonarr Download Clients settings](/images/manual/use-cases/arrs-sonarr-download-clients-settings1.png#bordered)

   - **Host**: Enter the internal entrance URL of qBittorrent. For example, `https://44e535c5.alexmiles.olares.com`.
   - **Port**: Enter `443`.
   - **Use SSL**: Enable this option.
   - **Username** and **Password**:
      - If your qBittorrent client requires authentication, enter your username and password.
      - If you use the default qBittorrent settings without a password, leave the two fields blank.
4. Click **Test**. A green checkmark appears, indicating the connection is successful.
5. Select **Save**. qBittorrent appears in the **Download Clients** section as enabled.

   ![Sonarr Download Clients enabled](/images/manual/use-cases/arrs-sonarr-download-clients-enabled.png#bordered)

## Connect an indexer manager to a media manager

To automatically search for media files across multiple indexers (search sites), you must connect an indexer manager like Prowlarr to your media managers.

The following steps demonstrate how to connect Prowlarr to Sonarr. You can apply the same process for other media managers.

### Step 1: Obtain the Sonarr API Key

1. Open Sonarr, click **Settings** from the left sidebar, and then select **General**.
2. In the **Security** section, note down the API Key. In this case, it is `e4ee9f376d754fd3b7146629d737644f`.

   ![Sonarr API key](/images/manual/use-cases/arrs-sonarr-api.png#bordered)

### Step 2: Add indexers in Prowlarr

1. Open Prowlarr and sign in.

   ![Prowlarr landing page](/images/manual/use-cases/arrs-prowlarr-landing.png#bordered)

2. Click **Add New Indexer**.
3. Add your preferred indexers and ensure they connect successfully. For example, to add Uindex:

   a. Search for Uindex, and then click it from the results list.

   ![Prowlarr add an indexer](/images/manual/use-cases/arrs-prowlarr-add-indexer.png#bordered)

   b. Click **Test**. A green checkmark appears, indicating the connection is successful.

   :::tip
   If the connection test fails, the indexer might require a Cloudflare bypass. For instructions on resolving this issue, see [Access Cloudflare-protected sites in Prowlarr with FlareSolverr](flaresolverr.md).
   :::   

   c. Click **Save**.

4. Close the **Add Indexer** window. Prowlarr displays the enabled indexers.

   ![Prowlarr indexers added](/images/manual/use-cases/arrs-prowlarr-indexer-added.png#bordered)

### Step 3: Sync Prowlarr with Sonarr

1. In Prowlarr, click **Settings** from the left sidebar, and then select **Apps**.
2. Click **Apps**.

   ![Prowlarr add apps](/images/manual/use-cases/arrs-prowlarr-add-apps.png#bordered)

3. Click <span class="material-symbols-outlined">add_2</span>, and then select the application you want to connect, that is Sonarr.
4. In the **Add Application - Sonarr** window, specify the following settings:

   - **Prowlarr Server**: Enter the internal entrance URL of Prowlarr, such as `https://e5e5b409.alexmiles.olares.com`.
   - **Sonarr Server**: Enter the Entrance URL of Sonarr, such as `https://9691c178.alexmiles.olares.com`.
   - **API Key**: Enter the API key you noted down previously.

   ![Prowlarr add apps configuration](/images/manual/use-cases/arrs-prowlarr-add-apps-confi1.png#bordered)

5. Click **Test**. A green checkmark appears, indicating the connection is successful.
6. Click **Save**. Sonarr appears in the **Applications** section, and Prowlarr automatically pushes the indexers to Sonarr.

   ![Prowlarr apps added](/images/manual/use-cases/arrs-prowlarr-apps-added.png#bordered)

7. To verify the sync, open Sonarr, and then go to **Settings** > **Indexers**. You can see the data sources imported from Prowlarr.

   ![Prowlarr Sonarr sync verify](/images/manual/use-cases/arrs-prowlarr-sync-verify.png#bordered)

   Now when you add a new TV show in Sonarr, it searches these indexers for available files and triggers qBittorrent to download them.

## Use Jackett and other media managers

### Add an indexer from Jackett

If you already use Jackett, you can connect an individual indexer directly to Sonarr or Radarr.

1. Install **Jackett** from Market. In Jackett, add an indexer you have permission to use. Test it, then copy its **Torznab Feed** URL and the Jackett **API Key**.
2. Get Jackett's internal entrance URL as described above. If the feed uses `localhost`, replace the scheme, host, and port with that entrance URL. Keep the entire `/api/v2.0/indexers/...` path from the [Jackett Torznab URL](https://github.com/Jackett/Jackett#jackett-torznab-query-syntax).
3. In Sonarr or Radarr, go to **Settings** > **Indexers**, add **Torznab**, and select **Custom**. Enter a name, the feed URL, and the API key. Click **Test** and save after the test succeeds.

### Choose a library folder

Create a library folder under **Home** in Files. Keep it separate from the [download client's destination](download-clients-upgrade.md) so you can distinguish completed downloads from imported media.

| App | Example in Files | Path to enter in the app |
|:---|:---|:---|
| [Radarr](https://wiki.servarr.com/radarr/quick-start-guide#root-folders) | `Home/Movies` | `/olares/userdata/home/Movies` |
| [Lidarr](https://wiki.servarr.com/lidarr/quick-start-guide#media-management) | `Home/Music` | `/olares/userdata/home/Music` |
| [SickChill](https://github.com/SickChill/sickchill/wiki/Show-settings-explained#adding-an-existing-show) | `Home/TV` | `/home/TV` |

In Radarr or Lidarr, add the corresponding root folder under **Settings** > **Media Management**. In SickChill, select `/home/TV` when adding a series. If your download client saves files under `Home/Downloads`, look for the same files in `/home/Downloads` in SickChill. Its `/downloads` and `/tv` folders use separate app storage.

## Connect a subtitle manager to a media manager

To automatically download missing subtitles for your media library, you must connect a subtitle manager like Bazarr to your media managers (Sonarr and Radarr).

The following steps demonstrate how to connect Bazarr to Sonarr.

1. Open Bazarr from the Launchpad, and then click **Sonarr** from the left sidebar.
2. Toggle on **Enabled**, and then specify the following settings:

   - **Address**: Enter the internal entrance URL of Sonarr, excluding the `https://` prefix. For example, `9691c178.alexmiles.olares.com`.
   - **Port**: Enter `443`.
   - **API Key**: Enter the Sonarr API Key you noted down earlier.
   - **SSL**: Enable this option.

3. Click **Test**. Bazarr displays the connected Sonarr version number if the connection is successful.

   ![Bazarr connection success](/images/manual/use-cases/arrs-bazarr-test-connection1.png#bordered)

4. Select **Save** in the upper-left corner.

   Bazarr now monitors Sonarr. Whenever Sonarr downloads a TV show, Bazarr automatically detects it and downloads the corresponding subtitles according to your language settings.

## FAQ

### Why can I not connect certain apps, like JDownloader, to my media managers?

Some apps are not supported by the *Arr media managers because they do not implement the API expected by Sonarr, Radarr, and their counterparts. For example, JDownloader cannot be connected to Sonarr or Radarr because the *Arr apps do not include a JDownloader-compatible download client integration.

For the full list of supported download clients and integrations, refer to the official [Servarr Wiki](https://wiki.servarr.com/en/sonarr/supported).

### Why does my connection test fail?

- **Check the URL format**: Review the requirements for the specific application you configure.
  - **Prowlarr connecting to Sonarr**: Use the `https://` prefix.
  - **Sonarr connecting to qBittorrent** or **Bazarr connecting to Sonarr**: Enter the internal entrance URL without the `https://` prefix.
- **Verify the port**: Ensure you set the port to `443`.
- **Enable SSL**: For connections on port `443`, make sure the SSL or Use SSL option is enabled.

## Learn more

- [Access Cloudflare-protected sites in Prowlarr with FlareSolverr](flaresolverr.md): Bypass Cloudflare challenges for indexer sites.
- [Servarr Wiki](https://wiki.servarr.com/)
