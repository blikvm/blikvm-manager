# Security and privacy

Operate Manager only behind an authenticated administrator session. Treat all discovery announcements and imported records as untrusted suggestions. Review addresses before saving or opening them. Discovery IDs and successful probes are not proof of ownership. Recheck the address and certificate if an address changes hands.

The service stores aliases, LAN and VPN addresses, public domains, mDNS names, device metadata, groups and notes in a SQLite file under the host-provided state directory. This file and JSON exports are **not encrypted**. Protect them like a network inventory. Do not put secrets in notes. There is no telemetry or cloud sync. Manager only uses multicast DNS and direct checks of configured endpoints. A private LAN may span routed networks. Apply local firewall policy as appropriate.

Never include customer inventories, device logs, tokens, keys, host paths or screenshots with identifiable data in issues or contributions. Use synthetic records. Do not publish a security issue with sensitive details. Contact the maintainers privately first.

Probes use only an anonymous HTTPS GET to the fixed liveness endpoint. Local and VPN targets allow self-signed certificates for availability checks only. Public domains require trusted certificates and public IPv4 DNS answers. Checks can contact configured public servers while the directory is open.
