# `device`

## Overview

The `device` component keeps one record per login session and one per client (LarePass, browser, olares-cli) for every user. The authentication gateway writes it; Settings reads a user's own device list and push targets from it.

This directory holds only its deployment manifests under `.olares/config/cluster/`. The service is shipped as the `beclab/device` image; to upgrade it, change the image tag in `.olares/config/cluster/deploy/device_deploy.yaml`. The upgrade Jobs that import legacy device records use the same image and the `device-import` ServiceAccount.
