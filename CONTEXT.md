# IPDB Context

IPDB is a Go read-only IP lookup database library and command-line utility for mapping IPv4/IPv6 addresses to geographical region records.

## Language

**Region**:
The public 5-field IP ownership record containing Country, Region, City, ISP, and ASN.
_Avoid_: Location, GeoIP, IPInfo

**IPDB File**:
A compressed binary file format (v1) containing crc32c checksum, gzip payload, and columnar dictionary-compressed region index.
_Avoid_: DB file, binary database

**ipdbcli**:
The command-line IP lookup utility residing in `cmd/ipdbcli`.
_Avoid_: ip-lookup-tool, ipcli

**CLI Database Resolution**:
The order of precedence for locating the database file in `ipdbcli`:
1. `-db` command line flag
2. `IPDB_FILE` environment variable
3. Built-in embedded IPDB database (`//go:embed default.ipdb`)
