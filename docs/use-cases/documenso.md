---
outline: [2, 3]
description: Documenso assigns signature fields to recipients in a PDF. Use your own address to check the signing process before inviting someone else.
head:
  - - meta
    - name: keywords
      content: "Olares, Documenso, PDF, signatures, SMTP"
app_version: "1.0.16"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

# Prepare a document for signing in Documenso

Documenso assigns signature fields to recipients in a PDF. Use your own address to check the signing process before inviting someone else.

## Set up delivery

1. [Configure SMTP in Olares](../manual/configure-smtp.md) for verification and signing emails.
2. Install Documenso from Market on Olares 1.12.6 or later. Keep the default `smtp-auth` transport for an SMTP account with a username and password.
3. Open Documenso from Launchpad, create an account, and complete email verification if prompted.

## Check a signing link

1. Upload a sample PDF, add yourself as a signer, and place a signature field assigned to your address.
2. Send the invitation to yourself and open the link on the intended device. Confirm that you can reach the document and see your field. Other recipients also need access to the [Olares entrance](../manual/olares/settings/manage-entrance.md).

## Learn more

- [Send a document with Documenso](https://docs.documenso.com/docs/users/getting-started/send-first-document)
