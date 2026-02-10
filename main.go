// SPDX-License-Identifier: Unlicense

package main

import (
	"encoding/binary"
	"flag"
	"fmt"
	"net"
	"os"
	"slices"
	"sync"
	"time"

	systemdDaemon "github.com/coreos/go-systemd/v22/daemon"
	"github.com/vishvananda/netlink"
	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv6"
)

const IFA_F_TEMPORARY = 0x01

type ifaceList []string

func (i *ifaceList) String() string {
	return ""
}

func (i *ifaceList) Set(value string) error {
	*i = append(*i, value)
	return nil
}

var ifaces ifaceList
var withdrawAndExit bool
var dryRun bool

func isPublicIPv6(ip net.IP) bool {
	if ip == nil {
		return false
	}
	// Check if it's an IPv6 address
	if len(ip) != net.IPv6len {
		return false
	}
	if !ip.IsGlobalUnicast() {
		return false
	}
	// ULA fc00::/7
	if ip[0]&0xfe == 0xfc {
		return false
	}
	return true
}

func prefix64(ip net.IP) net.IPNet {
	mask := net.CIDRMask(64, 128)
	return net.IPNet{
		IP:   ip.Mask(mask),
		Mask: mask,
	}
}

func sendWithdrawRA(iface *net.Interface, prefix net.IPNet) error {
	// Open a raw ICMPv6 socket directly
	c, err := net.ListenPacket("ip6:ipv6-icmp", "::")
	if err != nil {
		return err
	}
	defer c.Close() //nolint:errcheck

	// Wrap in ipv6.PacketConn to allow control messages
	pconn := ipv6.NewPacketConn(c)
	defer pconn.Close() //nolint:errcheck

	// Build Prefix Information Option
	pio := make([]byte, 32)
	pio[0] = 3                             // PIO type
	pio[1] = 4                             // length in 8-byte units
	pio[2] = 64                            // prefix length
	pio[3] = 0b11000000                    // L=1, A=1
	binary.BigEndian.PutUint32(pio[4:], 0) // Valid Lifetime
	binary.BigEndian.PutUint32(pio[8:], 0) // Preferred Lifetime
	copy(pio[16:], prefix.IP.To16())

	// RA header
	raHdr := make([]byte, 12)
	// Router Lifetime = 1800 seconds
	binary.BigEndian.PutUint16(raHdr[2:], 1800)

	// Marshal the ICMPv6 message
	msg := icmp.Message{
		Type: ipv6.ICMPTypeRouterAdvertisement,
		Code: 0,
		Body: &icmp.RawBody{
			Data: append(raHdr, pio...),
		},
	}
	b, err := msg.Marshal(nil)
	if err != nil {
		return err
	}

	// Send the RA out the specified interface
	cm := &ipv6.ControlMessage{
		IfIndex:  iface.Index,
		HopLimit: 255,
	}
	dst := &net.UDPAddr{IP: net.ParseIP("ff02::1")} // link-local all-nodes multicast

	// Send the RA 3 times, 1 second apart
	for i := 0; i < 3; i++ {
		if _, err := pconn.WriteTo(b, cm, dst); err != nil {
			return err
		}
		if i != 2 {
			time.Sleep(1 * time.Second)
		}
	}

	return nil
}

func withdrawPrefixFromInterface(iface *net.Interface, prefix net.IPNet) {
	fmt.Printf("Withdrawing prefix %s on %s\n", prefix.String(), iface.Name)

	if dryRun {
		fmt.Printf("[DRY RUN] Skipping RA send\n")
		return
	}

	if err := sendWithdrawRA(iface, prefix); err != nil {
		fmt.Printf("RA send failed on %s: %v\n", iface.Name, err)
	}
}

func withdrawCurrentPrefixes() {
	var wg sync.WaitGroup

	for _, ifaceName := range ifaces {
		iface, err := net.InterfaceByName(ifaceName)
		if err != nil {
			fmt.Printf("Failed to get interface %s: %v\n", ifaceName, err)
			continue
		}

		nlAddrs, err := netlink.AddrList(netlink.NewLinkBond(netlink.LinkAttrs{Index: iface.Index}), netlink.FAMILY_V6)
		if err != nil {
			fmt.Printf("Failed to get netlink addresses for %s: %v\n", ifaceName, err)
			continue
		}

		for _, nlAddr := range nlAddrs {
			ip := nlAddr.IP
			if !isPublicIPv6(ip) {
				continue
			}

			// Skip temporary/privacy addresses
			if nlAddr.Flags&IFA_F_TEMPORARY != 0 {
				continue
			}

			wg.Add(1)
			go func(iface *net.Interface, prefix net.IPNet) {
				defer wg.Done()
				withdrawPrefixFromInterface(iface, prefix)
			}(iface, prefix64(ip))
		}
	}

	wg.Wait()
}

func main() {
	flag.Var(&ifaces, "iface", "Interface to monitor (repeatable)")
	flag.BoolVar(&withdrawAndExit, "withdraw-and-exit", false, "Withdraw all current prefixes and exit")
	flag.BoolVar(&dryRun, "dry-run", false, "Print actions without sending RAs")
	flag.Parse()

	if len(ifaces) == 0 {
		fmt.Println("At least one -iface must be specified")
		flag.Usage()
		os.Exit(1)
	}

	if withdrawAndExit {
		fmt.Println("Withdrawing all current prefixes...")
		withdrawCurrentPrefixes()
		fmt.Println("Done.")
		return
	}

	updates := make(chan netlink.AddrUpdate)
	done := make(chan struct{})
	if err := netlink.AddrSubscribe(updates, done); err != nil {
		fmt.Printf("Failed to subscribe to netlink events: %v\n", err)
		os.Exit(1)
	}

	// Notify systemd we are ready
	systemdDaemon.SdNotify(false, systemdDaemon.SdNotifyReady) //nolint:errcheck

	fmt.Println("IPv6 prefix withdrawal monitor started")

	for addrUpdate := range updates {
		// Only act on deleted addresses
		if addrUpdate.NewAddr {
			continue
		}

		// Skip temporary/privacy addresses
		if addrUpdate.Flags&IFA_F_TEMPORARY != 0 {
			continue
		}

		ip := addrUpdate.LinkAddress.IP
		if !isPublicIPv6(ip) {
			continue
		}

		iface, err := net.InterfaceByIndex(addrUpdate.LinkIndex)
		if err != nil {
			fmt.Printf("Failed to get interface for link index %d: %v\n", addrUpdate.LinkIndex, err)
			continue
		}

		if !slices.Contains(ifaces, iface.Name) {
			continue
		}

		go withdrawPrefixFromInterface(iface, prefix64(ip))
	}
}
