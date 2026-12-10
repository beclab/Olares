# `backup-server`

## Overview

The `backup-server` component provides backups for directories, applications, and clusters in Olares.

This directory holds only its deployment manifests and CRDs under `.olares/config/cluster/`. The service is shipped as the `beclab/backup-server` image; to upgrade it, change `$backupVersion` in `.olares/config/cluster/deploy/backup_server.yaml`.
