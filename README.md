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

Install the systemd service [withdraw-ra.service](withdraw-ra.service) (customize the interface list in ExecStart) or run `withdraw-ra` manually.

Optionally install [withdraw-ra-shutdown.service](withdraw-ra-shutdown.service) to withdraw all prefixes on system shutdown. This ensures a clean deprecation of prefixes when the router is shutting down.

## Options

- `-iface <interface>`: Interface to monitor (repeatable). At least one interface must be specified.
- `-withdraw-and-exit`: Withdraw all current prefixes from the specified interfaces and exit immediately. Useful for cleanup on shutdown.
- `-dry-run`: Print all actions without actually sending Router Advertisements. Useful for testing and debugging.

## Examples

Monitor multiple interfaces in daemon mode:
```
withdraw-ra -iface eth0 -iface eth1
```

Withdraw all current prefixes and exit:
```
withdraw-ra -iface eth0 -withdraw-and-exit
```

Test what would be withdrawn without sending RAs:
```
withdraw-ra -iface eth0 -withdraw-and-exit -dry-run
```
