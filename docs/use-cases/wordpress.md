---
outline: [2, 3]
description: Olares initializes WordPress with the administrator account you specify during installation. Visitors see the public site at the root address, and editors sign in at /wp-admin.
head:
  - - meta
    - name: keywords
      content: "Olares, WordPress, MariaDB, wp-admin, site settings"
app_version: "1.1.28"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

# Set up a WordPress site

Olares initializes WordPress with the administrator account you specify during installation. Visitors see the public site at the root address, and editors sign in at `/wp-admin`.

## Open the dashboard

1. On Olares 1.12.7 or later, check that **MariaDB** 10 or later is running. Install it from Market if needed.
2. Install **WordPress** from Market. Set the administrator username and password, then wait for initialization to finish.
3. Open WordPress from Launchpad. Visit `/wp-admin` on the same domain and sign in with those credentials.

## Check the site before publishing

1. In the general settings, review the site title and administration email address. Replace the placeholder address with one you can access.
2. Create a post, save it as a draft, and preview it. Publish only when you're ready for visitors to see it.

## Learn more

- [Edit a post with the WordPress block editor](https://wordpress.org/documentation/article/wordpress-block-editor/)
