---
outline: [2, 3]
description: Create a Coder workspace on Olares with the Docker starter template and check where to keep project files between sessions.
head:
  - - meta
    - name: keywords
      content: "Olares, Coder, Docker, development environments"
app_version: "1.0.23"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

# Create a development workspace in Coder

Coder runs development environments on your Olares device. The Market package includes a Docker service and configures Coder's access URL for you.

## Set up the Docker template

1. Install **Coder** from Market on Olares 1.12.6 or later and open it from Launchpad.
2. On a new instance, create the first administrator account. Sign in to the Coder dashboard.
3. Open **Templates**. If there's no Docker template, [create one from the Docker starter template](https://coder.com/docs/templates/managing-templates). Review the template and publish it.

## Open a workspace

1. Choose the Docker template, click **Create Workspace**, and give the workspace a name.
2. Wait for the workspace to start, then open its web terminal. With the Docker starter template, the user's home directory is stored on a persistent volume. Run these commands there.

   ```sh
   mkdir -p ~/projects
   echo "Hello from Olares" > ~/projects/hello.txt
   ```

3. Close the terminal. In **Workspaces**, select the same workspace, reopen the terminal, and run `cat ~/projects/hello.txt`.

Other templates may store files differently. Check where your template stores project files and back them up before deleting the workspace.

## Learn more

- [Start and stop workspaces in Coder](https://coder.com/docs/workspaces/workspace-management#start-and-stop-workspaces)
