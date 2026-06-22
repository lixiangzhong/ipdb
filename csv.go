package ipdb

import (
	"encoding/csv"
	"fmt"
	"io"
	"net/netip"
	"os"
	"sort"
	"strings"

	"github.com/lixiangzhong/ipdb/internal/ipv4"
	"github.com/lixiangzhong/ipdb/internal/ipv6"
)

// CSV column names accepted by LoadCSV.
const (
	columnStartIP = "start_ip"
	columnEndIP   = "end_ip"
	columnCountry = "country"
	columnRegion  = "region"
	columnCity    = "city"
	columnISP     = "isp"
	columnASN     = "asn"
)

// requiredCSVColumns defines the complete public CSV schema.
var requiredCSVColumns = []string{
	columnStartIP,
	columnEndIP,
	columnCountry,
	columnRegion,
	columnCity,
	columnISP,
	columnASN,
}

// csvRowRange is a parsed CSV row ready for validation and index insertion.
type csvRowRange struct {
	line     int
	regionID uint32
	start4   uint32
	end4     uint32
	start6   ipv6.Addr
	end6     ipv6.Addr
}

// LoadCSV builds an immutable DB from a CSV stream.
func LoadCSV(reader io.Reader) (*DB, error) {
	builder, err := parseCSV(reader)
	if err != nil {
		return nil, err
	}

	return builder.build()
}

// OpenCSV opens path and builds an immutable DB from its CSV contents.
func OpenCSV(path string) (*DB, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	return LoadCSV(file)
}

// parseCSV parses CSV rows into a reusable builder for CSV loading and dedicated-file compilation.
func parseCSV(reader io.Reader) (*csvBuilder, error) {
	csvReader := csv.NewReader(reader)
	csvReader.FieldsPerRecord = -1

	header, err := csvReader.Read()
	if err != nil {
		return nil, fmt.Errorf("read csv header: %w", err)
	}

	columns, err := parseCSVHeader(header)
	if err != nil {
		return nil, err
	}

	builder := newCSVBuilder()
	for {
		row, err := csvReader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read csv row: %w", err)
		}

		line, _ := csvReader.FieldPos(0)
		if err := builder.addRow(line, row, columns); err != nil {
			return nil, err
		}
	}

	return builder, nil
}

// csvBuilder collects parsed rows and deduplicated regions before constructing DB indexes.
type csvBuilder struct {
	regions    []Region
	regionIDs  map[Region]uint32
	ipv4Ranges []csvRowRange
	ipv6Ranges []csvRowRange
}

// newCSVBuilder creates an empty CSV builder.
func newCSVBuilder() *csvBuilder {
	emptyRegion := Region{}
	return &csvBuilder{
		regions:   []Region{emptyRegion},
		regionIDs: map[Region]uint32{emptyRegion: 0},
	}
}

// addRow parses, validates, and stores one CSV row.
func (builder *csvBuilder) addRow(line int, row []string, columns map[string]int) error {
	startText, err := csvField(line, row, columns, columnStartIP)
	if err != nil {
		return err
	}
	endText, err := csvField(line, row, columns, columnEndIP)
	if err != nil {
		return err
	}

	startAddr, err := parseCSVAddr(line, columnStartIP, startText)
	if err != nil {
		return err
	}
	endAddr, err := parseCSVAddr(line, columnEndIP, endText)
	if err != nil {
		return err
	}
	if startAddr.Is4() != endAddr.Is4() {
		return fmt.Errorf("line %d: start_ip and end_ip must use the same IP family", line)
	}

	region, err := parseCSVRegion(line, row, columns)
	if err != nil {
		return err
	}
	regionID := builder.regionID(region)

	if startAddr.Is4() {
		return builder.addIPv4Range(line, startAddr, endAddr, regionID)
	}
	return builder.addIPv6Range(line, startAddr, endAddr, regionID)
}

// build validates overlap rules and returns an immutable DB.
func (builder *csvBuilder) build() (*DB, error) {
	if err := validateIPv4Ranges(builder.ipv4Ranges); err != nil {
		return nil, err
	}
	if err := validateIPv6Ranges(builder.ipv6Ranges); err != nil {
		return nil, err
	}

	ipv4Index := ipv4.NewIndex()
	for _, rowRange := range builder.ipv4Ranges {
		ipv4Index.Add(rowRange.start4, rowRange.end4, rowRange.regionID)
	}
	ipv4Index.Build()

	ipv6Index := ipv6.NewIndex()
	for _, rowRange := range builder.ipv6Ranges {
		ipv6Index.Add(rowRange.start6, rowRange.end6, rowRange.regionID)
	}
	ipv6Index.Build()

	return &DB{
		regions: builder.regions,
		ipv4:    ipv4Index,
		ipv6:    ipv6Index,
	}, nil
}

// addIPv4Range converts and stores one IPv4 range.
func (builder *csvBuilder) addIPv4Range(line int, startAddr, endAddr netip.Addr, regionID uint32) error {
	start := ipv4ToUint32(startAddr)
	end := ipv4ToUint32(endAddr)
	if start > end {
		return fmt.Errorf("line %d: start_ip is greater than end_ip", line)
	}

	builder.ipv4Ranges = append(builder.ipv4Ranges, csvRowRange{
		line:     line,
		regionID: regionID,
		start4:   start,
		end4:     end,
	})
	return nil
}

// addIPv6Range converts and stores one IPv6 range.
func (builder *csvBuilder) addIPv6Range(line int, startAddr, endAddr netip.Addr, regionID uint32) error {
	start := ipv6FromAddr(startAddr)
	end := ipv6FromAddr(endAddr)
	if ipv6.Less(end, start) {
		return fmt.Errorf("line %d: start_ip is greater than end_ip", line)
	}

	builder.ipv6Ranges = append(builder.ipv6Ranges, csvRowRange{
		line:     line,
		regionID: regionID,
		start6:   start,
		end6:     end,
	})
	return nil
}

// regionID returns an existing ID for region or allocates a new one.
func (builder *csvBuilder) regionID(region Region) uint32 {
	if regionID, ok := builder.regionIDs[region]; ok {
		return regionID
	}

	regionID := uint32(len(builder.regions))
	builder.regions = append(builder.regions, region)
	builder.regionIDs[region] = regionID
	return regionID
}

// parseCSVHeader maps normalized header names to their column indexes.
func parseCSVHeader(header []string) (map[string]int, error) {
	columns := make(map[string]int, len(header))
	for columnIndex, name := range header {
		normalized := normalizeCSVColumn(name)
		if normalized == "" {
			continue
		}
		if _, exists := columns[normalized]; exists {
			return nil, fmt.Errorf("csv header: duplicate column %q", normalized)
		}
		columns[normalized] = columnIndex
	}

	for _, requiredColumn := range requiredCSVColumns {
		if _, ok := columns[requiredColumn]; !ok {
			return nil, fmt.Errorf("csv header: missing required column %q", requiredColumn)
		}
	}

	return columns, nil
}

// normalizeCSVColumn trims spaces and makes header matching case-insensitive.
func normalizeCSVColumn(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// parseCSVRegion reads the five public ownership fields from a CSV row.
func parseCSVRegion(line int, row []string, columns map[string]int) (Region, error) {
	country, err := csvField(line, row, columns, columnCountry)
	if err != nil {
		return Region{}, err
	}
	region, err := csvField(line, row, columns, columnRegion)
	if err != nil {
		return Region{}, err
	}
	city, err := csvField(line, row, columns, columnCity)
	if err != nil {
		return Region{}, err
	}
	isp, err := csvField(line, row, columns, columnISP)
	if err != nil {
		return Region{}, err
	}
	asn, err := csvField(line, row, columns, columnASN)
	if err != nil {
		return Region{}, err
	}

	return Region{
		Country: country,
		Region:  region,
		City:    city,
		ISP:     isp,
		ASN:     asn,
	}, nil
}

// csvField returns a field value by normalized column name and reports short rows with line context.
func csvField(line int, row []string, columns map[string]int, column string) (string, error) {
	columnIndex := columns[column]
	if columnIndex >= len(row) {
		return "", fmt.Errorf("line %d: missing field %q", line, column)
	}

	return strings.TrimSpace(row[columnIndex]), nil
}

// parseCSVAddr parses and normalizes an IP address from a CSV field.
func parseCSVAddr(line int, column, value string) (netip.Addr, error) {
	addr, err := netip.ParseAddr(value)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("line %d: invalid %s %q", line, column, value)
	}

	return addr.Unmap(), nil
}

// validateIPv4Ranges rejects overlapping IPv4 ranges.
func validateIPv4Ranges(ranges []csvRowRange) error {
	sortIPv4Ranges(ranges)
	for rangeIndex := 1; rangeIndex < len(ranges); rangeIndex++ {
		previous := ranges[rangeIndex-1]
		current := ranges[rangeIndex]
		if current.start4 <= previous.end4 {
			return fmt.Errorf("line %d: overlapping IPv4 range with line %d", current.line, previous.line)
		}
	}

	return nil
}

// validateIPv6Ranges rejects overlapping IPv6 ranges.
func validateIPv6Ranges(ranges []csvRowRange) error {
	sortIPv6Ranges(ranges)
	for rangeIndex := 1; rangeIndex < len(ranges); rangeIndex++ {
		previous := ranges[rangeIndex-1]
		current := ranges[rangeIndex]
		if !ipv6.Less(previous.end6, current.start6) {
			return fmt.Errorf("line %d: overlapping IPv6 range with line %d", current.line, previous.line)
		}
	}

	return nil
}

// sortIPv4Ranges orders IPv4 ranges by start address.
func sortIPv4Ranges(ranges []csvRowRange) {
	sort.Slice(ranges, func(leftIndex, rightIndex int) bool {
		return ranges[leftIndex].start4 < ranges[rightIndex].start4
	})
}

// sortIPv6Ranges orders IPv6 ranges by start address.
func sortIPv6Ranges(ranges []csvRowRange) {
	sort.Slice(ranges, func(leftIndex, rightIndex int) bool {
		return ipv6.Less(ranges[leftIndex].start6, ranges[rightIndex].start6)
	})
}

// ipv4ToUint32 converts a normalized IPv4 address to uint32 in network byte order.
func ipv4ToUint32(addr netip.Addr) uint32 {
	octets := addr.As4()
	return uint32(octets[0])<<24 | uint32(octets[1])<<16 | uint32(octets[2])<<8 | uint32(octets[3])
}

// ipv6FromAddr converts a normalized IPv6 address to the internal hi/lo representation.
func ipv6FromAddr(addr netip.Addr) ipv6.Addr {
	bytes := addr.As16()
	return ipv6.Addr{
		Hi: uint64(bytes[0])<<56 | uint64(bytes[1])<<48 | uint64(bytes[2])<<40 | uint64(bytes[3])<<32 |
			uint64(bytes[4])<<24 | uint64(bytes[5])<<16 | uint64(bytes[6])<<8 | uint64(bytes[7]),
		Lo: uint64(bytes[8])<<56 | uint64(bytes[9])<<48 | uint64(bytes[10])<<40 | uint64(bytes[11])<<32 |
			uint64(bytes[12])<<24 | uint64(bytes[13])<<16 | uint64(bytes[14])<<8 | uint64(bytes[15]),
	}
}
