---
outline: [2, 3]
description: Hasura provides a GraphQL console for exploring data. A built-in query lets you check the connection before creating a table.
head:
  - - meta
    - name: keywords
      content: "Olares, Hasura, GraphQL, console, admin secret"
app_version: "1.0.20"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

# Run a GraphQL query in Hasura

Hasura provides a GraphQL console for exploring data. A built-in query lets you check the connection before creating a table.

## Open the console

1. Install Hasura from Market on Olares 1.12.7 or later. Keep the [entrance private](../manual/olares/settings/manage-entrance.md). The Olares package uses a preset administrator secret.
2. Open Hasura from Launchpad. When prompted for the admin secret, use the value in the [Hasura listing](https://www.olares.com/market/app/market.olares/hasura). Keep this secret out of browser apps you distribute.

## Query the root type

1. In the API explorer, replace the sample query with the following read-only query.

   ```graphql
   query CheckConnection {
     __typename
   }
   ```
2. Run the query and look for `data.__typename` in the response. You can now add tables to the schema.

## Learn more

- [Create a table and query data in the Hasura console](https://hasura.io/docs/2.0/getting-started/docker-simple/)
