---
outline: [2, 3]
description: Mattermost uses a public site entrance on Olares. Anyone who can reach the address can open the sign-in page. Mattermost manages team membership and channel access.
head:
  - - meta
    - name: keywords
      content: "Olares, Mattermost, team chat, server URL"
app_version: "1.0.18"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

# Set up a Mattermost team

Mattermost uses a public site entrance on Olares. Anyone who can reach the address can open the sign-in page. Mattermost manages team membership and channel access.

## Create a team

1. Install **Mattermost** from Market on Olares 1.12.7 or later. Open the site from Launchpad and create the first administrator account promptly.
2. Follow the setup prompts to create a team. Choose a team name and confirm its URL.
3. Review who can join the site before sending invitations. To limit access at the Olares level, [review the entrance policy](../manual/olares/settings/manage-entrance.md).

## Connect the desktop or mobile app

1. Copy the site address from your browser. Keep `https://` and the domain. Remove the team name and any channel path.
2. Add a server in the Mattermost client, enter the site address, and sign in with your Mattermost account.
3. Check that your team and channels appear. If the client cannot reach the server, open the same address in a browser on that device and check for an Olares sign-in prompt.

## Learn more

- [Create and organize Mattermost teams](https://docs.mattermost.com/end-user-guide/collaborate/organize-using-teams.html)
- [Invite people to a workspace](https://docs.mattermost.com/end-user-guide/collaborate/invite-people.html)
