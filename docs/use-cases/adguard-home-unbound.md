---
outline: [2, 3]
description: Test AdGuard Home and Unbound on Olares from a single LAN device before changing any network-wide DNS settings.
head:
  - - meta
    - name: keywords
      content: "Olares, AdGuard Home and Unbound, LAN DNS, DNS filtering"
app_version: "AdGuard Home 1.0.12, Unbound 1.0.10"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

# Test AdGuard Home and Unbound on your LAN

AdGuard Home filters DNS queries. Unbound can resolve names recursively. You can install either app separately. Both require an Olares administrator.

| Market app | Management interface | DNS port (TCP and UDP) |
|:---|:---|:---|
| AdGuard Home (Olares 1.12.6+) | Web setup wizard and dashboard | `53` |
| Unbound (Olares 1.12.7+) | **Unbound Terminal** for editing `unbound.conf` | `5335` |

## Check the DNS service

1. Install the app from Market. For AdGuard Home, open it from Launchpad, keep the web interface on port `80` and DNS on `53`, and set administrator credentials. Unbound starts with a persistent configuration and needs outbound DNS access on port `53` for recursive queries.
2. [Find the Olares LAN IP](../manual/best-practices/local-access.md). On a computer on the same LAN with `dig` installed, replace `192.168.1.20` with that IP. Run the command for the app you installed.

   ```sh
   # AdGuard Home
   dig @192.168.1.20 -p 53 example.org

   # Unbound
   dig @192.168.1.20 -p 5335 example.org
   ```

3. Look for an address in **ANSWER SECTION**. For AdGuard Home, confirm the query also appears in **Query Log**.

## Try filtering on one device

Note the device's original DNS settings. Set its DNS server to the Olares LAN IP only after the AdGuard Home test succeeds. Most device settings use port `53` and can't specify Unbound's `5335`. If sites stop loading, restore the original DNS settings.

## Learn more

- [Set up DNS filtering on your devices with AdGuard Home](https://adguard-dns.io/kb/adguard-home/getting-started/)
- [Configure a resolver with Unbound’s unbound.conf](https://unbound.docs.nlnetlabs.nl/en/latest/manpages/unbound.conf.html)
