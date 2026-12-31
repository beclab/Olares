---
outline: [2, 3]
description: GitLab provides separate Olares entrances for the project website and supporting services. Use the GitLab entrance to manage projects and copy repository URLs.
head:
  - - meta
    - name: keywords
      content: "Olares, GitLab, Git, HTTPS, access token"
app_version: "1.0.22"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

# Clone a GitLab project from Olares

GitLab provides separate Olares entrances for the project website and supporting services. Use the GitLab entrance to manage projects and copy repository URLs.

## Create a private project

1. Install GitLab from Market on Olares 1.12.6 or later. Set a unique initial password for `root`. Use 8–128 characters with uppercase and lowercase letters, a digit, and a symbol. Avoid your name and the strings `gitlab`, `devops`, and `root`.
2. Open **GitLab** from Launchpad and sign in as `root` with that password. Review [sign-up permissions](https://docs.gitlab.com/administration/settings/sign_up_restrictions/) on the public site and [create a regular user](https://docs.gitlab.com/user/profile/account/create_accounts/) for daily work.
3. Sign in as that user, create a blank project named `notes`, choose private visibility, and initialize the repository with a README.

## Connect Git on your computer

1. In the project, open **Code** and copy the HTTPS clone URL. Create a [personal access token](https://docs.gitlab.com/user/profile/personal_access_tokens/) for this user with `read_repository` and an expiration date.
2. In a terminal on your computer with Git installed, replace the example URL with the one you copied and run the command.

   ```bash
   git clone https://gitlab.example.com/alex/notes.git
   ```
3. Enter the regular username and supply the token at the password prompt. Check for the README in the local `notes` directory.

## Learn more

- [Clone a GitLab repository](https://docs.gitlab.com/topics/git/clone/)
- [Create a separate token for Market Source](../manual/market-source-access-token.md#gitlab)
