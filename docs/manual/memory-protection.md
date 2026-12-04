---
outline: [2, 3]
description: Learn how Olares memory protection works, why apps can stop before memory is full, and why Dashboard may show different usage.
head:
  - - meta
    - name: keywords
      content: Olares, memory protection, app stopped, memory eviction, RAM, large models, Dashboard
---

# Memory protection and automatic app stops

Olares stops apps to free RAM when available memory runs low. This protects the services that keep your device running. Because the system keeps a safety margin, an app can stop before memory is full.

This page explains how Olares reserves memory for the system, when memory protection stops apps, and why Dashboard can still show available memory.

## How memory protection works

Olares reserves part of RAM for Linux and core system services. Olares apps and the services that support them share the remaining memory budget.

Memory protection watches both this shared budget and total RAM usage across the device. When it needs to free memory, it uses a process called eviction. An affected app shows **Stopped**, and its running tasks are interrupted.

The examples below illustrate three protection rules. Each rule can trigger eviction on its own. Eviction begins when any one of the following conditions is met:

| Protection rule | What it watches | When it triggers eviction |
|---|---|---|
| Soft eviction | Memory used within the shared budget | Usage stays above the soft threshold for one continuous minute. |
| Hard eviction | Memory used within the shared budget | Usage crosses the hard threshold. Eviction begins immediately. |
| Whole-device protection | Total RAM usage, including Linux and programs outside Olares | Total RAM usage crosses the whole-device threshold. Hard eviction begins immediately. |

## Example: A device with 96 GiB of RAM

The following situations use a 96 GiB device to show each protection rule separately.

### System reservation

Olares calculates the reservation from the device’s RAM and system configuration. In this example, it reserves about 5.17 GiB:

| Reserved for | Amount |
|---|---|
| Core system services | 3.25 GiB |
| Linux kernel | 2% of 96 GiB = 1.92 GiB |
| Total | 3.25 + 1.92 = 5.17 GiB |

This leaves a shared memory budget of 96 − 5.17 = 90.83 GiB for Olares apps and services.

The reservation determines the size of this budget. Whole-device protection separately monitors how much RAM the system and apps actually use.

![System reservation on a 96 GiB device](/images/manual/memory-protection-reservation.svg)

### Normal usage: Running a large model

In this example, a large model runs across the CPU and GPU, with some model weights held in RAM. Running the model uses 60 GiB of RAM for those weights, caches, and other working data.

Other Olares apps and services use 12 GiB. Together, they use 72 GiB of the 90.83 GiB shared budget. This leaves 18.83 GiB available and keeps usage below both eviction thresholds.

![Normal usage with 72 GiB used and 18.83 GiB remaining](/images/manual/memory-protection-normal.svg)

### Soft eviction: High usage continues for one minute

Soft eviction keeps a 10% safety margin within the shared budget. That puts the usage threshold at 90%:

90.83 × 90% ≈ 81.75 GiB.

Suppose the model uses 60 GiB and other apps and services use 24 GiB. Their total usage is 84 GiB, above the soft threshold.

![Soft eviction threshold crossed at 84 GiB of usage](/images/manual/memory-protection-soft.svg)

If usage stays above 81.75 GiB for one minute, soft eviction starts to free memory by stopping apps. A brief rise above the threshold gives usage time to fall again.

### Hard eviction: Memory runs critically low

Hard eviction uses a smaller safety margin of 5%. Its usage threshold is 95% of the same shared budget:

90.83 × 95% ≈ 86.29 GiB.

Suppose usage rises quickly. The model uses 60 GiB and other apps and services use 28 GiB, bringing the total to 88 GiB.

![Hard eviction threshold crossed at 88 GiB of usage](/images/manual/memory-protection-hard.svg)

Usage has crossed the hard threshold. Olares starts hard eviction immediately, without waiting for the soft rule’s one-minute period to finish.

### Whole-device protection: Total RAM usage is too high

Linux and programs running outside Olares can use more RAM than the system reservation. Whole-device protection therefore checks their actual usage together with the memory used by Olares apps and services.

This rule keeps a 5% safety margin across the full 96 GiB of RAM:

96 × 95% = 91.20 GiB.

Consider a different situation. Olares apps and services use 72 GiB, while Linux and programs outside Olares use 20 GiB. Total usage is 72 + 20 = 92 GiB.

![Whole-device protection triggered at 92 GiB of total usage](/images/manual/memory-protection-device.svg)

The apps are within their shared budget, but total usage has crossed the whole-device threshold. Olares starts hard eviction to free RAM.

## Why Dashboard can still show room available

[Dashboard](olares/resources-usage.md) shows memory usage for your device and apps. You can use it to see which apps use the most RAM and how usage changes over time.

An app can show **Stopped** while Dashboard still shows available memory. Two things explain this:

- **Protection starts before memory is full.** The safety margins in the examples above leave RAM available so the system can keep running.
- **Dashboard and memory protection count cached data differently.** Linux keeps recently read files in RAM to speed up access. Dashboard treats this cache as available memory, while memory protection counts some of it as still in use.

As a result, the usage shown in Dashboard can be lower than the usage that triggers memory protection.

## If an app has stopped

Free RAM by stopping unused apps or reducing the work running on your device, then resume the affected app.

- [Stop unused apps and resume an app](olares/market/market.md#how-to-resume-my-application).
- [Release memory that remains in use after stopping a shared app](help/ts-free-memory.md).
- [Get technical support](help/request-technical-support.md) if apps keep stopping. Include your Olares version, the app or model, and the time it stopped.
