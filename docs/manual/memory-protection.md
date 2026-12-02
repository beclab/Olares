---
outline: [2, 3]
description: Learn how Olares memory protection works, why apps can stop before memory is full, and why Dashboard may show different usage.
head:
  - - meta
    - name: keywords
      content: Olares, memory protection, app stopped, memory eviction, RAM, large models, Dashboard
---

# Memory protection and automatic app stops

Olares can stop apps to free RAM when available memory runs low. This protects the services that keep your device running. The system leaves a safety margin, so an app can appear as **Stopped** while some memory is still available.

This page explains how much memory is available to apps, when Olares stops apps to free memory, and how to read the memory usage shown in Dashboard. The examples use a device with 96 GiB of RAM.

## How memory protection works

Olares sets aside memory for Linux and the underlying services. Its apps and components share the remaining budget. Protection rules watch both this shared budget and the whole device, leaving a safety margin before either runs out.

When a protection threshold is reached, the underlying system stops a running component to release memory. This is called eviction. If that component belongs to an app, Olares stops the app and its running tasks.

Three rules cover memory pressure within the shared budget and across the whole device:

| Protection rule | Memory it watches | When eviction can begin |
|---|---|---|
| Soft eviction | The shared budget for Olares apps and components | Less than 10% remains for one minute. |
| Hard eviction | The shared budget for Olares apps and components | Less than 5% remains. Eviction can begin immediately. |
| Whole-device protection | All RAM, including Linux services and programs outside Olares | Less than 5% remains. This is also hard eviction and can begin immediately. |

## Example: A device with 96 GiB of memory

The following examples show how Olares calculates memory thresholds on a device with 96 GiB of system-recognized RAM.

### System reservation: 5.17 GiB in this example

Olares calculates the reservation from the services the device runs, its total RAM, and its configuration. In this single-device example, the service and kernel allowances make up the reservation:

| Part of the reservation | Calculation |
|---|---|
| Underlying services | 3.25 GiB |
| Linux kernel allowance | 2% of 96 GiB = 1.92 GiB |
| Total reservation | 3.25 + 1.92 = 5.17 GiB |

Subtracting the reservation leaves a shared budget of 96 − 5.17 = 90.83 GiB for Olares apps and components.

![Of 96 GiB of RAM, 5.17 GiB is reserved for the underlying system, leaving a shared budget of 90.83 GiB for Olares apps and components.](/images/manual/memory-protection-reservation.svg)

### Normal usage: Running a large model

Running a large model uses RAM for model weights, caches, and other working data. In this example, running the model uses 60 GiB of RAM.

Other Olares apps and components use another 12 GiB. Their combined usage is 72 GiB, leaving 18.83 GiB in the shared budget. This is below both eviction thresholds for that budget.

![Running the model uses 60 GiB of RAM and other Olares apps and components use 12 GiB. Of their 90.83 GiB shared budget, 18.83 GiB remains.](/images/manual/memory-protection-normal.svg)

### Soft eviction: Less than 10% remains for one minute

The soft rule keeps a 10% safety margin in the shared budget. The usage threshold is therefore 90% of 90.83 GiB:

90.83 × 90% ≈ 81.75 GiB.

Suppose running the model still uses 60 GiB of RAM, while other apps and components now use 24 GiB. Their combined usage is 84 GiB, above the 81.75 GiB threshold. If it stays above that threshold for one minute, soft eviction can stop an app to release memory.

![Running the model uses 60 GiB of RAM and other apps and components use 24 GiB, for a total of 84 GiB. This crosses the 81.75 GiB soft eviction line, leaving 6.83 GiB in the shared budget.](/images/manual/memory-protection-soft.svg)

### Hard eviction: Less than 5% remains in the shared budget

The hard rule uses a smaller safety margin of 5%. Its usage threshold is 95% of the same shared budget:

90.83 × 95% ≈ 86.29 GiB.

If running the model uses 60 GiB of RAM and other apps and components use 28 GiB, their total reaches 88 GiB. This crosses the hard threshold, allowing eviction to begin immediately.

![Running the model uses 60 GiB of RAM and other apps and components use 28 GiB, for a total of 88 GiB. This crosses the 86.29 GiB hard eviction line, leaving 2.83 GiB in the shared budget.](/images/manual/memory-protection-hard.svg)

### Whole-device protection: Less than 5% of total RAM remains

A separate hard rule watches all RAM on the device, including Linux services and programs started outside Olares. Its threshold is 95% of the full 96 GiB:

96 × 95% = 91.20 GiB.

Suppose Olares apps and components use 72 GiB again, below their own thresholds. Linux services and programs running directly on Ubuntu use another 20 GiB. The whole device now uses 92 GiB, above the 91.20 GiB threshold. This triggers whole-device protection, which can stop an Olares app to release memory.

![Olares apps and components use 72 GiB and Linux services and programs outside Olares use 20 GiB. Total RAM usage is 92 GiB, crossing the 91.20 GiB whole-device hard eviction line, with 4 GiB remaining.](/images/manual/memory-protection-device.svg)

## How Olares chooses apps to stop

Olares chooses which apps to stop based on their memory usage and the system's protection rules. An increase in one app's memory use can cause another app on the same device to stop. Stopped apps release RAM, and their running tasks are interrupted.

## Why Dashboard can still show room available

[Dashboard](olares/resources-usage.md) shows how much memory your device and apps are using. Use it to find apps using a lot of RAM and see how their usage changes. If you have several devices, check the device where the app stopped.

You may see available memory in Dashboard even when an app has stopped because of memory pressure. Dashboard and the protection mechanism calculate usage differently, especially for cached files.

Linux keeps recently read files in RAM so it can read them faster next time. Dashboard leaves more of this file cache out of its usage figure. Memory protection includes some of it, so it can reach a stopping threshold while Dashboard still shows available memory. A sudden rise in usage may also happen between Dashboard updates.

## If an app has stopped

Stop unused apps or reduce the workload to free memory, then resume the affected app.

- [Stop unused apps and resume an app](olares/market/market.md#how-to-resume-my-application).
- [Release memory that remains in use after stopping a shared app](help/ts-free-memory.md).
- [Get technical support](help/request-technical-support.md) if the cause is unclear or stops continue. Include your Olares version, the app or model, and the time it stopped.
