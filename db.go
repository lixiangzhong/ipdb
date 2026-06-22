package ipdb

import (
	"net/netip"

	"github.com/lixiangzhong/ipdb/internal/ipv4"
	"github.com/lixiangzhong/ipdb/internal/ipv6"
)

// DB is an immutable IP ownership database. It is safe for concurrent lookup after loading.
type DB struct {
	metadata string
	regions  []Region
	ipv4     *ipv4.Index
	ipv6     *ipv6.Index
}

// Metadata returns the optional metadata string stored in a dedicated IPDB file.
func (db *DB) Metadata() string {
	if db == nil {
		return ""
	}

	return db.metadata
}

// Find parses ip and returns the matching ownership record.
func (db *DB) Find(ip string) (Region, bool) {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return Region{}, false
	}

	return db.FindAddr(addr)
}

// FindAddr returns the matching ownership record for a pre-parsed IP address.
func (db *DB) FindAddr(addr netip.Addr) (Region, bool) {
	if db == nil {
		return Region{}, false
	}

	addr = addr.Unmap()
	if addr.Is4() {
		return db.findIPv4(addr)
	}
	if addr.Is6() {
		return db.findIPv6(addr)
	}

	return Region{}, false
}

// findIPv4 converts an IPv4 address into the internal uint32 representation and queries the IPv4 index.
func (db *DB) findIPv4(addr netip.Addr) (Region, bool) {
	if db.ipv4 == nil {
		return Region{}, false
	}

	octets := addr.As4()
	value, ok := db.ipv4.Find(uint32(octets[0])<<24 | uint32(octets[1])<<16 | uint32(octets[2])<<8 | uint32(octets[3]))
	if !ok {
		return Region{}, false
	}

	return db.regionByID(value)
}

// findIPv6 converts an IPv6 address into the internal hi/lo representation and queries the IPv6 index.
func (db *DB) findIPv6(addr netip.Addr) (Region, bool) {
	if db.ipv6 == nil {
		return Region{}, false
	}

	bytes := addr.As16()
	value, ok := db.ipv6.Find(ipv6.Addr{
		Hi: uint64(bytes[0])<<56 | uint64(bytes[1])<<48 | uint64(bytes[2])<<40 | uint64(bytes[3])<<32 |
			uint64(bytes[4])<<24 | uint64(bytes[5])<<16 | uint64(bytes[6])<<8 | uint64(bytes[7]),
		Lo: uint64(bytes[8])<<56 | uint64(bytes[9])<<48 | uint64(bytes[10])<<40 | uint64(bytes[11])<<32 |
			uint64(bytes[12])<<24 | uint64(bytes[13])<<16 | uint64(bytes[14])<<8 | uint64(bytes[15]),
	})
	if !ok {
		return Region{}, false
	}

	return db.regionByID(value)
}

// regionByID resolves an internal region ID into the public Region value.
func (db *DB) regionByID(regionID uint32) (Region, bool) {
	if int(regionID) >= len(db.regions) {
		return Region{}, false
	}

	return db.regions[regionID], true
}
