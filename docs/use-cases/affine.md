---
outline: [2, 3]
description: Connect AFFiNE Desktop to a self-hosted server on Olares and check that a workspace syncs with the browser.
head:
  - - meta
    - name: keywords
      content: "Olares, AFFiNE, self-hosting, workspace sync"
app_version: "1.0.31"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

# Sync an AFFiNE workspace with your desktop

AFFiNE Desktop can open local workspaces and workspaces hosted on Olares. For changes to appear on both devices, open the same server workspace in both clients.

## Set up the server

1. Install **AFFiNE** from Market on Olares 1.12.7 or later.
2. In **Settings** > **Applications** > **AFFiNE**, select the **AFFiNE** entrance and copy its HTTPS **Endpoint**.
3. For a new server, open `https://<affine-host>/admin/setup` using the hostname from the endpoint. [Create the first administrator account](https://docs.affine.pro/self-host-affine/install/after-installation#create-the-first-admin-account).
4. Open AFFiNE from Launchpad. Sign in with that account and create a workspace on the server.

## Connect AFFiNE Desktop

1. On your computer, enable [LarePass VPN](../manual/larepass/private-network.md) so the desktop client can access the internal entrance.
2. Open the [workspace list](https://docs.affine.pro/self-host-affine/install/after-installation#optional---connect-your-affine-in-desktop-app) in the upper left of AFFiNE Desktop. Add a self-hosted server and paste the original HTTPS endpoint without `/admin/setup`.
3. Sign in to that server with the same account and open the workspace you created.
4. Add a page on the desktop and check for it in your browser. If it's missing, check the selected server and workspace in both clients.

## Learn more

- [Export and import AFFiNE workspaces](https://docs.affine.pro/core-concepts/elements-of-affine/workspaces#export-and-import-workspace-data)
