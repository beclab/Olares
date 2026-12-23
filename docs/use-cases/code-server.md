---
outline: [2, 3]
description: Code Server opens a browser editor with the Code folder from Olares Files mounted at /home/coder.
head:
  - - meta
    - name: keywords
      content: "Olares, Code Server, workspace, project folder"
app_version: "1.0.21"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

# Open an Olares project in Code Server

Code Server opens a browser editor with the Code folder from Olares Files mounted at `/home/coder`.

## Open the project folder

1. Install **Code Server** from Market on Olares 1.12.7 or later.
2. In Files, open **Home** > **Code**. Create a folder named `demo` or copy your project here.
3. Open Code Server from Launchpad. Choose **File** > **Open Folder** and enter `/home/coder/demo`. Replace `demo` with your folder name if needed.

## Check where your edits are saved

1. Create `hello.txt` in the editor, type a line, and save it.
2. In Files, open `Home/Code/demo/hello.txt`. Both views show the same file.

## Learn more

- [Work with folders and workspaces in VS Code](https://code.visualstudio.com/docs/editing/workspaces/workspaces)
- [Install extensions in code-server](https://coder.com/docs/code-server/FAQ)
- [Run the Supabase notes example in Code Server](supabase.md#run-the-notes-application-in-code-server)
