---
outline: [2, 3]
description: Gitea hosts Git repositories on your Olares device. You can keep the repository private even though the site uses a public entrance.
head:
  - - meta
    - name: keywords
      content: "Olares, Gitea, Git, repository, access token"
app_version: "1.0.31"
doc_version: "1.1"
doc_updated: "2026-12-30"
---

# Clone your first Gitea repository

Gitea hosts Git repositories on your Olares device. You can keep the repository private even though the site uses a public entrance.

Gitea requires Olares 1.12.7 or later.

## Initialize Gitea

:::warning Check your SSH settings before upgrading
Back up both the app and its database before upgrading. Gitea now uses its built-in SSH server on port 22. If you customized OpenSSH, review your settings before switching.
:::

1. Install Gitea from Market. Open it from Launchpad and complete the initial setup promptly.
2. Keep the PostgreSQL settings supplied by Olares. Check that the base URL uses the HTTPS domain you opened. Expand the administrator account settings, enter a username, email, and password, and finish installation.
3. Sign in and create a private repository named `notes`. Initialize it with a README so you have a file to clone.

## Clone over HTTPS

1. Open the repository and copy its HTTPS clone URL. In your Gitea account settings, open **Applications** and create a token with read access to private repositories and the `read:repository` scope.
2. In a terminal on your computer with Git installed, run `git clone` followed by the copied URL. Replace the example URL with yours.

   ```bash
   git clone https://gitea.example.com/alex/notes.git
   ```
3. When prompted, enter your Gitea username and use the token as the password. Open the local `notes` folder and check for the README.

## Learn more

- [Manage access token scopes in Gitea](https://docs.gitea.com/development/api-usage/#personal-access-tokens)
- [Create a separate token for Market Source](../manual/market-source-access-token.md#gitea)
