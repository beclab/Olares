---
outline: [2, 3]
description: Create a GitHub, GitLab, or Gitea personal access token to connect your app repository to Market Source.
head:
  - - meta
    - name: keywords
      content: Olares, Market Source, GitHub token, GitLab token, Gitea token, personal access token, custom app store
---

# Create an access token for Market Source

Market Source uses an access token to connect to or create a repository for your app configurations, and to configure update notifications. Follow the steps for your Git provider below to generate a token, then enter it in Market Source.

## GitHub

1. Open [GitHub](https://github.com) and sign in with the account that owns or can manage the repository.
2. Click the profile picture in the upper-right corner and select **Settings**.
3. At the bottom of the left sidebar, click **Developer settings**.
4. Expand **Personal access tokens**, select **Fine-grained tokens**, and click **Generate new token**.
5. If GitHub shows **Confirm access**, complete the identity check, such as entering the current code from your authenticator app and clicking **Verify**.
6. On the **New fine-grained personal access token** page, fill in the token details:
   - **Token name**: Enter a unique name, such as `market-source`.
   - **Description**: Optional. Enter a note to identify what the token is used for.
   - **Resource owner**: Select the personal account or organization that owns the repository. The token can only modify resources under this owner. To let Market Source create a repository, select your personal account, because Market Source does not create repositories under an organization.
   - **Expiration**: Choose when the token expires. The token stops working after this date.
7. Under **Repository access**, choose the scope based on whether the repository already exists:
   - Existing repository: Select **Only select repositories**, click **Select repositories**, and select the target repository from the list.
   - Repository to be created by Market Source: Select **All repositories** so the token can create new repositories. This also grants access to existing repositories under the selected owner.
8. Under **Permissions**, configure the repository permissions:

   a. Make sure the **Repositories** tab is selected, then click **Add permissions**.

   b. Search for and add each permission in the table below. For each permission you add, open the **Access: Read-only** dropdown and select **Read and write**.

   | Permission | Access | Purpose |
   | --- | --- | --- |
   | Contents | Read and write | Read app configurations and write files such as sample apps |
   | Pull requests | Read and write | Process pull requests for app updates |
   | Webhooks | Read and write | Send repository update notifications to Market Source |
   | Metadata | Read-only | Added automatically by GitHub to read basic repository information |

   c. If Market Source needs to create the repository, also add **Repository creation** with **Read and write** access.

   ![GitHub repository permissions and access levels](/images/manual/olares/market-source-github-permissions.png#bordered)

9. Click **Generate token**, then click **Generate token** again in the confirmation dialog.
10. Copy the generated token and save it in a secure place before closing the page.
11. Return to the **Configure the code repository** page in Market Source and paste the token into **Access token**.

:::warning Keep your token secure
- Copy the token immediately and store it in a password manager or another secure location. You cannot view the full token again after closing or refreshing the page.
- Do not share the token with others, paste it into chat messages or public documents, or commit it to a repository.
- If you lose the token or suspect it has been exposed, delete it on the **Fine-grained tokens** page in GitHub, generate a new one with the same permissions, and update it in Market Source.
- Market Source loses repository access when the token expires. Generate a replacement token and update it in Market Source before the expiration date.
:::

## GitLab

1. Open Market on Olares and search for **GitLab**.
2. Click **Get**, then click **Install**. When prompted to configure environment variables, set a password for `GITLAB_INITIAL_ROOT_PASSWORD` and click **Confirm**.
3. Once installation finishes, click **Open**.
4. On the GitLab sign-in page, enter `root` as the username and the password you set during installation, then click **Sign in**.
5. Click your avatar and select **Preferences**.
6. In the **User settings** sidebar, expand **Access** and click **Personal access tokens**.
7. Click **Add new token** and fill in the token details:
   - **Token name**: Enter a unique name, such as `market-source`.
   - **Description**: Optional. Enter a note to identify what the token is used for.
   - **Expiration date**: Choose when the token expires.
8. Under **Select scopes**, select `api`. This grants API read and write access to the groups and projects your account can access. For `root`, this includes all projects on the instance.

   ![The api checkbox selected under Select scopes in GitLab](/images/manual/olares/market-source-gitlab-scope.png#bordered)

9. Click **Generate token**. Under **Your token**, click **Copy token** and save it in a secure place before leaving the page.
10. Return to the **Configure the code repository** page in Market Source and paste the token into **Access token**.

:::warning Keep your token secure
- Copy the token immediately and store it in a password manager or another secure location. You cannot view the full token again after closing or refreshing the page.
- Do not share the token with others, paste it into chat messages or public documents, or commit it to a repository.
- If you lose the token or suspect it has been exposed, revoke it on the **Personal access tokens** page in GitLab, generate a new one with the `api` scope, and update it in Market Source.
- Market Source loses repository access when the token expires. Generate a replacement token and update it in Market Source before the expiration date.
:::

## Gitea

1. Open Market on Olares and search for **Gitea**.
2. Click **Get**, then click **Install**. Once installation finishes, click **Open**.
3. On the **Initial Configuration** page, expand **Administrator Account Settings** under **Optional Settings**. Set a username, email address, and password for the administrator account, then click **Install Gitea**.
4. If prompted to sign in, use the account you just created.
5. Click your avatar in the upper-right corner and select **Settings**.
6. In the left sidebar, click **Applications**.
7. Under **Manage Access Tokens**, expand **Generate New Token** and fill in the token details:
   - **Token Name**: Enter a name, such as `market-source`.
   - **Repository and Organization Access**: Keep **All (public, private, and limited)** selected, and select **Read and Write** for **issue**, **repository**, and **user**. Leave the other permissions at **No Access**.

   ![Gitea permissions with Read and Write selected for issue, repository, and user](/images/manual/olares/market-source-gitea-permissions.png#bordered)

8. Click **Generate Token**.
9. Click **Copy** in the confirmation message and save the token before leaving the page. Gitea displays the full token only once.
10. Return to the **Configure the code repository** page in Market Source and paste the token into **Access token**.

:::warning Keep your token secure
- Copy the token immediately and store it in a password manager or another secure location. You cannot view the full token again after closing or refreshing the page.
- Do not share the token with others, paste it into chat messages or public documents, or commit it to a repository.
- If you lose the token or suspect it has been exposed, delete it on the **Applications** page in Gitea, generate a new one with the same permissions, and update it in Market Source.
:::
