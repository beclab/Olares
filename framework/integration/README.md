# `integration`

## Overview

The `integration` component keeps the third-party accounts and cookies that users save in Olares. System services read them with their own identity, and only what the user allows.

This directory holds only its deployment manifests under `.olares/config/cluster/`. The service is shipped as the `beclab/integration-server` image; to upgrade it, change the image tag in `.olares/config/cluster/deploy/integration-native.yaml`.
