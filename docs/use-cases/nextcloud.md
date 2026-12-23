---
outline: [2, 3]
description: Check the storage mounts created by Nextcloud on Olares, review who can access them, and open a file from Home.
head:
  - - meta
    - name: keywords
      content: "Olares, Nextcloud, external storage, file access"
app_version: "1.0.34"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

# Access Olares files in Nextcloud

Nextcloud on Olares sets up two local storage mounts for you. Files in these folders are the same files you see in Olares Files.

## Set up the administrator account

1. On Olares 1.12.7 or later, make sure **RabbitMQ** 4 or later is installed. Ask your Olares administrator to install it from Market if needed.
2. Install **Nextcloud** from Market. Set `NEXTCLOUD_ADMIN_USER` and `NEXTCLOUD_ADMIN_PASSWORD`. Use at least three letters or numbers, including one letter, for the username. The password must contain at least eight characters with uppercase and lowercase letters, a number, and a special character.
3. Open Nextcloud from Launchpad and sign in with those credentials.

## Check storage access

1. Open the avatar menu and go to **Administration settings** > **External storage**. On a new installation, look for these entries.

   | Folder in Nextcloud | Local path | Location in Olares Files |
   |:---|:---|:---|
   | **Home Storage** | `/home_storage` | **Home** |
   | **External Storage** | `/external_storage` | External storage |

2. Before adding other Nextcloud users, review **Available for** on both rows. If only you need access, select your account and save. A mount available to everyone can expose the entire folder to other Nextcloud users.
3. In Olares Files, place a test file in **Home**. In Nextcloud, open **Files** > **Home Storage** and look for the file.

If you upgraded, existing [local storage mounts](https://docs.nextcloud.com/server/stable/admin_manual/configuration_files/external_storage/local.html) may have different names. Check the local path and access rules before adding another mount.

## Learn more

- [Manage user and group access to external storage in Nextcloud](https://docs.nextcloud.com/server/stable/admin_manual/configuration_files/external_storage_configuration_gui.html#user-and-group-permissions)
