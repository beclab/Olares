# `integration`

## Overview

The `integration` component serves the third-party accounts and cookies that users save in Olares to other system services.

This directory holds only its deployment manifests under `.olares/config/cluster/`. The service is shipped as the `beclab/integration-server` image; to upgrade it, change the image tag in `.olares/config/cluster/deploy/integration_deploy.yaml`.
