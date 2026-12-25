---
outline: [2, 3]
description: Manage Linux computers on your LAN with Hermes Agent over SSH. Set up key-based authentication, check disk space across hosts, and troubleshoot connections.
head:
  - - meta
    - name: keywords
      content: Olares, Hermes Agent, AI agent, SSH, LAN automation, key-based authentication, disk space
app_version: "1.0.4"
doc_version: "1.2"
doc_updated: "2026-12-25"
---

# Manage LAN computers with Hermes Agent over SSH

Hermes Agent is an AI assistant that can run commands and scripts on LAN computers over SSH. Specify the destination and task in your prompt. Available operations depend on the remote account's permissions.

For example, before you back up your files, you can ask Hermes to check how much space is available on a Linux server. You can also compare disk space across multiple servers in the same chat.

:::warning Which app do I have?
If you use **Hermes Agent (Legacy)**, follow the [**Legacy SSH guide**](hermes-ssh-1.12.7.md).
:::

## Learning objectives

In this guide, you will learn how to:

- Configure key-based SSH authentication and confirm the target computer's identity.
- Ask Hermes to check disk space on one or more computers.
- Troubleshoot SSH connection and permission errors.

## Prerequisites

- [Hermes Agent installed on Olares and connected to a model](hermes.md#install-hermes-agent).
- A Linux computer on your LAN that accepts SSH connections and allows key-based login for your account.
- Network access from the Olares device to the target computer's SSH port, which defaults to `22`.

## Prepare the connection

Hermes runs commands in a sandbox, an isolated workspace that keeps tools and scripts separate from the app itself. Hermes is already configured to connect to the sandbox over SSH. Open the sandbox from the web terminal, then set up a separate SSH connection from the sandbox to your server.

This example uses `ubuntu@192.168.1.50`. Replace `ubuntu` with the username you use to log in to the Linux server over SSH and `192.168.1.50` with its LAN IP address.

:::tip Network access from Olares
Access from the computer where you open Hermes does not establish access from Olares. Routing between subnets, guest-network isolation, or firewall rules can block the connection.
:::

1. Open **Hermes Agent** from Launchpad.
2. In a chat, expand the right sidebar, click **+**, and select **Terminal**.
3. Connect to the built-in sandbox using the following command.

   ```bash
   ssh -p 2222 -i /remote/id -o StrictHostKeyChecking=yes sandbox@sandbox
   ```

   The prompt now starts with `sandbox@`. Port `2222` is for the sandbox. Keep this terminal open while you set up the connection to your server.

## Configure key-based authentication

Use key-based authentication for automated tasks. After you authorize the public key, Hermes can connect without asking for the account password. The steps below create a dedicated key. To reuse a key, follow [Use an existing private key](#existing-ssh-key).

### Step 1: Store a key in persistent app data

1. In the sandbox, create a key in the persistent app-data directory.

   ```bash
   mkdir -p /home/sandbox/.ssh
   chmod 700 /home/sandbox/.ssh
   ssh-keygen -t ed25519 -C "hermes-lan" -f /home/sandbox/.ssh/id_ed25519
   ```

   Keep an existing key instead of overwriting it. For unattended tasks, the key must be usable without a passphrase prompt. Press **Enter** twice to leave the passphrase empty when generating a dedicated automation key.

2. Restrict access to the private key and display the public key.

   ```bash
   chmod 600 /home/sandbox/.ssh/id_ed25519
   cat /home/sandbox/.ssh/id_ed25519.pub
   ```

   Copy the complete public-key line. Keep the private key in the sandbox. Do not paste it into a chat.

Files under `/home/sandbox` survive app restarts and container recreation. Back up the keys before uninstalling the app or deleting its data. App clones have their own data. Set up keys for each clone that needs SSH access.

### Step 2: Authorize the key on the target computer {#authorize-ssh-key}

On the target computer, open a terminal as the account Hermes will use, such as `ubuntu`.

If an administrator manages `~/.ssh/authorized_keys`, ask them to add the public key to that account's file. Then skip the first two steps below and check the server's fingerprint.

1. Prepare the account's SSH directory.

   ```bash
   mkdir -p "$HOME/.ssh"
   chmod 700 "$HOME/.ssh"
   touch "$HOME/.ssh/authorized_keys"
   chmod 600 "$HOME/.ssh/authorized_keys"
   ```

2. Open `$HOME/.ssh/authorized_keys` in a text editor. Append the public-key line from Hermes on a new line, preserving existing keys, and save the file.

3. Display the server's SSH host key fingerprint so you can check it on the first connection.

   ```bash
   ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub
   ```

### Step 3: Check the first connection {#check-ssh-connection}

If your server uses a port other than `22`, add `-p PORT` before `ubuntu@192.168.1.50` in both commands below and include the port in your chat prompts.

1. Return to the sandbox terminal in Hermes Agent and connect to the server.

   ```bash
   ssh -i /home/sandbox/.ssh/id_ed25519 \
     -o IdentitiesOnly=yes \
     -o UserKnownHostsFile=/home/sandbox/.ssh/known_hosts \
     ubuntu@192.168.1.50 'hostname && id -un'
   ```

   When prompted, enter `yes` only if the fingerprint matches the one shown on the server.

2. Check that you can connect without a password prompt.

   ```bash
   ssh -i /home/sandbox/.ssh/id_ed25519 \
     -o IdentitiesOnly=yes \
     -o BatchMode=yes \
     -o StrictHostKeyChecking=yes \
     -o UserKnownHostsFile=/home/sandbox/.ssh/known_hosts \
     -o ConnectTimeout=10 \
     ubuntu@192.168.1.50 'hostname && id -un'
   ```

   The command should return the target hostname and account information without a password prompt. `BatchMode=yes` returns an error when automatic authentication fails, so a task does not wait at a password prompt.

3. Type `exit` to leave the sandbox and return to the Hermes web terminal.

## Check disk space with Hermes

Once you've set up SSH access, you can ask Hermes to check disk space from chat. In this example, you'll check whether there's room for a photo backup on your server.

1. Open a browser chat or [terminal chat](hermes.md#option-2-terminal-chat) in Hermes Agent.
2. Send the following prompt. Replace the username, IP address, and backup size with your own.

   ```text
   Is there room for a 20 GB photo backup in my home folder on ubuntu@192.168.1.50?
   Check over SSH using only `df -h ~`.
   ```

3. Compare the available space in the reply with the size of your backup.

:::details Compare disk space on two computers (optional)
1. On the second computer, [authorize the public key](#authorize-ssh-key).
2. [Open the sandbox](#prepare-the-connection) and [check the first connection](#check-ssh-connection) to the second computer.
3. In the same chat, send the following prompt. Replace both usernames and IP addresses with your own. If you use a different key for each computer, include both key paths.

   ```text
   Which server has more space for my photo backup, ubuntu@192.168.1.50 or olares@192.168.1.60?
   Check my home folder on each server over SSH using only `df -h ~`.
   ```

4. Compare the available space on each computer in the reply.
:::

For other tasks, describe the commands or scripts to run and the order in which to run them. If you refer to a script, specify which computer stores it and its path.

:::info Remote sudo
Permissions on the remote computer come from its SSH account. Ask Hermes to use `sudo -n` for commands that require elevation. The account must have permission to run the command. If a password is required, `sudo -n` returns an error instead of waiting for input. Do not put a sudo password in the prompt.
:::

## Optional: Use an existing private key {#existing-ssh-key}

You can use an existing private key, including a PEM key, instead of generating a new one. SSH does not require a `.pem` filename. For unattended tasks, the key must be usable without a passphrase prompt.

1. In the [sandbox terminal](#prepare-the-connection), prepare the persistent SSH directory.

   ```bash
   mkdir -p /home/sandbox/.ssh
   chmod 700 /home/sandbox/.ssh
   ```

2. In Files, open **Data** > **hermesagent2** > **sandbox**, show hidden files, and upload the private key to `.ssh` as `lan-host.pem`. Keep the private key out of chat messages.

3. In the sandbox, restrict access to the private key and display its public key.

   ```bash
   chmod 600 /home/sandbox/.ssh/lan-host.pem
   ssh-keygen -y -f /home/sandbox/.ssh/lan-host.pem
   ```

4. If the target account does not already authorize this key, copy the public-key output and follow [Authorize the key on the target computer](#authorize-ssh-key).

5. Follow [Check the first connection](#check-ssh-connection), replacing `/home/sandbox/.ssh/id_ed25519` with `/home/sandbox/.ssh/lan-host.pem`. In your chat prompts, tell Hermes to use `/home/sandbox/.ssh/lan-host.pem` for SSH.

## Optional: Sign in manually with a password

For a manual SSH session, you can use a password if the target allows password authentication. This is an alternative to key-based login, not a prerequisite for agent tasks.

1. [Connect to the sandbox](#prepare-the-connection) in the Hermes web terminal.

2. Prepare the persistent SSH directory and connect to the server.

   ```bash
   mkdir -p /home/sandbox/.ssh
   chmod 700 /home/sandbox/.ssh
   ssh -o PubkeyAuthentication=no \
     -o PreferredAuthentications=password,keyboard-interactive \
     -o UserKnownHostsFile=/home/sandbox/.ssh/known_hosts \
     ubuntu@192.168.1.50
   ```

   For a different SSH port, add `-p PORT`. On the first connection, check the host-key fingerprint with the target computer's administrator before entering `yes`.

3. At the `ubuntu@192.168.1.50's password:` prompt, enter the remote account's password and press **Enter**. The input stays hidden. Once connected, you can run commands allowed for that account. Enter `exit` to close the remote session and `exit` again to leave the sandbox.

The standard SSH command does not automatically answer password prompts in background tasks. Use key-based authentication for tasks the agent runs independently. Do not put passwords in commands, scripts, or chat prompts.

## Troubleshoot SSH connections

| Symptom | What to check |
|:---|:---|
| Connection times out or is refused | Check the address, SSH port, server status, firewall, and routing from the Olares device to the target. Opening an Olares app entrance does not enable outgoing SSH. |
| `Permission denied` when editing `~/.ssh/authorized_keys` | On the target computer, run `ls -l ~/.ssh/authorized_keys` to check who owns the file. If `root` owns it, ask the administrator to append your public key. |
| `Permission denied (publickey)` | Check the remote username, matching public key in that account's `authorized_keys`, and private-key path. Keep the private key at mode 600 and `.ssh` at mode 700. |
| `Host key verification failed` | Complete the first connection interactively with the same `known_hosts` path. If a saved fingerprint changes, confirm the cause on the target before updating the saved entry. Keep host-key checking enabled. |
| `sudo: a password is required` | The account does not have passwordless permission for that command. Run an allowed read-only command or ask the host administrator for the required access. |

## Learn more

- [Run Hermes Agent on Olares](hermes.md): Chat with Hermes and connect it to other applications.
- [Manage Olares with Hermes Agent](hermes-olares-skills.md): Use the built-in Olares skills to manage your Olares device from chat.
