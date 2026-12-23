---
outline: [2, 3]
description: Hoppscotch lets you test an HTTP request in the browser before you set up account sync. Email sign-in uses the outgoing mail settings from Olares by default.
head:
  - - meta
    - name: keywords
      content: "Olares, Hoppscotch, REST, HTTP requests, SMTP"
app_version: "1.0.21"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

# Send a request with Hoppscotch

Hoppscotch lets you test an HTTP request in the browser before you set up account sync. Email sign-in uses the outgoing mail settings from Olares by default.

## Test a GET request

1. Install **Hoppscotch** from Market on Olares 1.12.6 or later. Open the app from Launchpad.
2. Select `GET` and enter `https://echo.hoppscotch.io/` as the request URL. Leave authentication empty.
3. Send the request. Check for status `200` and a response body containing `"method": "GET"`.

## Set up email sign-in

1. [Configure SMTP in Olares](../manual/configure-smtp.md). Keep `MAILER_USE_CUSTOM_CONFIGS` set to `true` to use the individual SMTP settings from Olares.
2. Choose email sign-in in Hoppscotch and enter your address. Open the sign-in link in the email to finish authentication.

## Learn more

- [Test REST APIs in Hoppscotch](https://docs.hoppscotch.io/documentation/features/rest-api-testing)
- [Import the Duix.Avatar API collection](duix-avatar.md#import-the-api-collection-to-hoppscotch)
