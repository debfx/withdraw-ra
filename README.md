# IPv6 Router Advertisement Prefix Withdrawal

Daemon that withdraws RAs from monitored interfaces when the corresponding IP is removed.

Whenever an IPv6 address is removed it sends an RA for the corresponding /64, deprecating
the prefix (ValidLifetime=0, PreferredLifetime=0).

This is specifically designed to work around a limitation in systemd-networkd:
https://github.com/systemd/systemd/issues/29651

> When using DHCPv6 Prefix Delegation, the assigned prefix can change during renewal or
> reconfiguration.
> When this happens, networkd announces the new prefix in an RA, but nodes using SLAAC
> still use the old prefix in addition to the new one. If the old prefix is no longer
> routable, connectivity can be broken for those nodes.

# Usage

Install the systemd service [withdraw-ra.service](withdraw-ra.service), customize the interface list.

Or run manually `withdraw-ra -iface eth0 -iface eth1`. Specify as many interfaces as you need.
