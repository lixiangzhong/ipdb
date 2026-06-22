package ipdb

import (
	"encoding/binary"
	"fmt"
)

// regionFieldRefs stores dictionary IDs for one Region record.
type regionFieldRefs struct {
	countryID uint64
	regionID  uint64
	cityID    uint64
	ispID     uint64
	asnID     uint64
}

// fieldDictionaries stores column-level string dictionaries and region references.
type fieldDictionaries struct {
	countries  []string
	regions    []string
	cities     []string
	isps       []string
	asns       []string
	regionRefs []regionFieldRefs
}

// encodePayload writes metadata, dictionaries, region records, and compact IP segments.
func encodePayload(flags uint64, regions []Region, ipv4Segments []compiledIPv4Segment, ipv6Segments []compiledIPv6Segment, metadata string) ([]byte, error) {
	dictionaries := buildFieldDictionaries(regions)
	writer := newPayloadWriter()
	writer.writeString(metadata)
	writer.writeStringDictionary(dictionaries.countries)
	writer.writeStringDictionary(dictionaries.regions)
	writer.writeStringDictionary(dictionaries.cities)
	writer.writeStringDictionary(dictionaries.isps)
	writer.writeStringDictionary(dictionaries.asns)
	writer.writeRegionRefs(dictionaries.regionRefs)
	if flags&flagIPv4 != 0 {
		writer.writeIPv4Segments(ipv4Segments)
	}
	if flags&flagIPv6 != 0 {
		writer.writeIPv6Segments(ipv6Segments)
	}
	return writer.bytes(), nil
}

// decodePayload reads a verified payload and expands it into the in-memory DB.
func decodePayload(flags uint64, payload []byte) (*DB, error) {
	reader := newPayloadReader(payload)
	metadata, err := reader.readString()
	if err != nil {
		return nil, err
	}
	dictionaries, err := reader.readFieldDictionaries()
	if err != nil {
		return nil, err
	}
	regions, err := reader.readRegions(dictionaries)
	if err != nil {
		return nil, err
	}
	ipv4Segments, err := reader.readIPv4Segments(flags, uint32(len(regions)))
	if err != nil {
		return nil, err
	}
	ipv6Segments, err := reader.readIPv6Segments(flags, uint32(len(regions)))
	if err != nil {
		return nil, err
	}
	if !reader.done() {
		return nil, fmt.Errorf("ipdb payload has trailing bytes")
	}

	return buildDBFromSegments(metadata, regions, ipv4Segments, ipv6Segments), nil
}

// stringDictionaryBuilder assigns stable IDs to one string column.
type stringDictionaryBuilder struct {
	values []string
	ids    map[string]uint64
}

// newStringDictionaryBuilder creates a dictionary where ID 0 is the empty string.
func newStringDictionaryBuilder() *stringDictionaryBuilder {
	return &stringDictionaryBuilder{
		values: []string{""},
		ids:    map[string]uint64{"": 0},
	}
}

// id returns an existing dictionary ID or appends a new value.
func (builder *stringDictionaryBuilder) id(value string) uint64 {
	if id, ok := builder.ids[value]; ok {
		return id
	}
	id := uint64(len(builder.values))
	builder.values = append(builder.values, value)
	builder.ids[value] = id
	return id
}

// buildFieldDictionaries performs column-level dictionary compression for Region records.
func buildFieldDictionaries(regions []Region) fieldDictionaries {
	countries := newStringDictionaryBuilder()
	regionNames := newStringDictionaryBuilder()
	cities := newStringDictionaryBuilder()
	isps := newStringDictionaryBuilder()
	asns := newStringDictionaryBuilder()
	refs := make([]regionFieldRefs, 0, max(len(regions)-1, 0))

	for regionIndex := 1; regionIndex < len(regions); regionIndex++ {
		region := regions[regionIndex]
		refs = append(refs, regionFieldRefs{
			countryID: countries.id(region.Country),
			regionID:  regionNames.id(region.Region),
			cityID:    cities.id(region.City),
			ispID:     isps.id(region.ISP),
			asnID:     asns.id(region.ASN),
		})
	}

	return fieldDictionaries{
		countries:  countries.values,
		regions:    regionNames.values,
		cities:     cities.values,
		isps:       isps.values,
		asns:       asns.values,
		regionRefs: refs,
	}
}

// payloadWriter appends varint-encoded payload values.
type payloadWriter struct {
	data []byte
}

// newPayloadWriter creates an empty payload writer.
func newPayloadWriter() *payloadWriter {
	return &payloadWriter{}
}

// bytes returns the encoded payload.
func (writer *payloadWriter) bytes() []byte {
	return writer.data
}

// writeUvarint appends one unsigned varint.
func (writer *payloadWriter) writeUvarint(value uint64) {
	writer.data = binary.AppendUvarint(writer.data, value)
}

// writeString appends one UTF-8 string with a byte-length prefix.
func (writer *payloadWriter) writeString(value string) {
	writer.writeUvarint(uint64(len(value)))
	writer.data = append(writer.data, value...)
}

// writeStringDictionary writes dictionary entries excluding the fixed empty string at ID 0.
func (writer *payloadWriter) writeStringDictionary(values []string) {
	writer.writeUvarint(uint64(len(values) - 1))
	for valueIndex := 1; valueIndex < len(values); valueIndex++ {
		writer.writeString(values[valueIndex])
	}
}

// writeRegionRefs writes region records excluding fixed empty Region ID 0.
func (writer *payloadWriter) writeRegionRefs(refs []regionFieldRefs) {
	writer.writeUvarint(uint64(len(refs)))
	for _, ref := range refs {
		writer.writeUvarint(ref.countryID)
		writer.writeUvarint(ref.regionID)
		writer.writeUvarint(ref.cityID)
		writer.writeUvarint(ref.ispID)
		writer.writeUvarint(ref.asnID)
	}
}

// writeIPv4Segments writes delta-encoded IPv4 transition segments.
func (writer *payloadWriter) writeIPv4Segments(segments []compiledIPv4Segment) {
	writer.writeUvarint(uint64(len(segments)))
	var previousStart uint32
	for _, segment := range segments {
		writer.writeUvarint(uint64(segment.start - previousStart))
		writer.writeUvarint(uint64(segment.regionID))
		previousStart = segment.start
	}
}

// writeIPv6Segments writes delta-encoded IPv6 high-64 transition segments.
func (writer *payloadWriter) writeIPv6Segments(segments []compiledIPv6Segment) {
	writer.writeUvarint(uint64(len(segments)))
	var previousStart uint64
	for _, segment := range segments {
		writer.writeUvarint(segment.startHi - previousStart)
		writer.writeUvarint(uint64(segment.regionID))
		previousStart = segment.startHi
	}
}

// payloadReader reads varint-encoded payload values.
type payloadReader struct {
	data   []byte
	offset int
}

// newPayloadReader creates a reader over a decoded payload byte slice.
func newPayloadReader(data []byte) *payloadReader {
	return &payloadReader{data: data}
}

// done reports whether the payload has been fully consumed.
func (reader *payloadReader) done() bool {
	return reader.offset == len(reader.data)
}

// readUvarint reads one unsigned varint.
func (reader *payloadReader) readUvarint(name string) (uint64, error) {
	value, bytesRead := binary.Uvarint(reader.data[reader.offset:])
	if bytesRead <= 0 {
		return 0, fmt.Errorf("invalid ipdb payload %s", name)
	}
	reader.offset += bytesRead
	return value, nil
}

// readString reads one length-prefixed UTF-8 string.
func (reader *payloadReader) readString() (string, error) {
	length, err := reader.readUvarint("string length")
	if err != nil {
		return "", err
	}
	if length > uint64(len(reader.data)-reader.offset) {
		return "", fmt.Errorf("ipdb payload string exceeds available bytes")
	}

	value := string(reader.data[reader.offset : reader.offset+int(length)])
	reader.offset += int(length)
	return value, nil
}

// readFieldDictionaries reads all five column-level string dictionaries.
func (reader *payloadReader) readFieldDictionaries() (fieldDictionaries, error) {
	countries, err := reader.readStringDictionary("country dictionary")
	if err != nil {
		return fieldDictionaries{}, err
	}
	regions, err := reader.readStringDictionary("region dictionary")
	if err != nil {
		return fieldDictionaries{}, err
	}
	cities, err := reader.readStringDictionary("city dictionary")
	if err != nil {
		return fieldDictionaries{}, err
	}
	isps, err := reader.readStringDictionary("isp dictionary")
	if err != nil {
		return fieldDictionaries{}, err
	}
	asns, err := reader.readStringDictionary("asn dictionary")
	if err != nil {
		return fieldDictionaries{}, err
	}

	return fieldDictionaries{countries: countries, regions: regions, cities: cities, isps: isps, asns: asns}, nil
}

// readStringDictionary reads dictionary entries and prepends fixed empty string ID 0.
func (reader *payloadReader) readStringDictionary(name string) ([]string, error) {
	count, err := reader.readUvarint(name + " count")
	if err != nil {
		return nil, err
	}
	values := make([]string, 1, int(count)+1)
	for range count {
		value, err := reader.readString()
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}

	return values, nil
}

// readRegions reads region records and resolves their string dictionary references.
func (reader *payloadReader) readRegions(dictionaries fieldDictionaries) ([]Region, error) {
	count, err := reader.readUvarint("region record count")
	if err != nil {
		return nil, err
	}
	regions := make([]Region, 1, int(count)+1)
	for range count {
		region, err := reader.readRegion(dictionaries)
		if err != nil {
			return nil, err
		}
		regions = append(regions, region)
	}

	return regions, nil
}

// readRegion reads one region record from five dictionary IDs.
func (reader *payloadReader) readRegion(dictionaries fieldDictionaries) (Region, error) {
	country, err := reader.readDictionaryValue(dictionaries.countries, "country")
	if err != nil {
		return Region{}, err
	}
	region, err := reader.readDictionaryValue(dictionaries.regions, "region")
	if err != nil {
		return Region{}, err
	}
	city, err := reader.readDictionaryValue(dictionaries.cities, "city")
	if err != nil {
		return Region{}, err
	}
	isp, err := reader.readDictionaryValue(dictionaries.isps, "isp")
	if err != nil {
		return Region{}, err
	}
	asn, err := reader.readDictionaryValue(dictionaries.asns, "asn")
	if err != nil {
		return Region{}, err
	}

	return Region{Country: country, Region: region, City: city, ISP: isp, ASN: asn}, nil
}

// readDictionaryValue reads one dictionary ID and resolves it to a string.
func (reader *payloadReader) readDictionaryValue(values []string, name string) (string, error) {
	id, err := reader.readUvarint(name + " id")
	if err != nil {
		return "", err
	}
	if id >= uint64(len(values)) {
		return "", fmt.Errorf("ipdb payload %s id out of range", name)
	}

	return values[id], nil
}

// readIPv4Segments conditionally reads and validates IPv4 transition segments.
func (reader *payloadReader) readIPv4Segments(flags uint64, regionCount uint32) ([]compiledIPv4Segment, error) {
	if flags&flagIPv4 == 0 {
		return nil, nil
	}
	count, err := reader.readUvarint("ipv4 segment count")
	if err != nil {
		return nil, err
	}
	segments := make([]compiledIPv4Segment, 0, int(count))
	var previousStart uint32
	for segmentIndex := range count {
		segment, err := reader.readIPv4Segment(segmentIndex, previousStart, regionCount)
		if err != nil {
			return nil, err
		}
		segments = append(segments, segment)
		previousStart = segment.start
	}

	return segments, validateDecodedIPv4Segments(segments)
}

// readIPv4Segment reads one delta-encoded IPv4 segment.
func (reader *payloadReader) readIPv4Segment(segmentIndex uint64, previousStart uint32, regionCount uint32) (compiledIPv4Segment, error) {
	delta, err := reader.readUvarint("ipv4 start delta")
	if err != nil {
		return compiledIPv4Segment{}, err
	}
	regionID, err := reader.readRegionID(regionCount)
	if err != nil {
		return compiledIPv4Segment{}, err
	}
	if segmentIndex == 0 && delta != 0 {
		return compiledIPv4Segment{}, fmt.Errorf("ipdb ipv4 first segment must start at 0")
	}
	if delta > uint64(^uint32(0)-previousStart) {
		return compiledIPv4Segment{}, fmt.Errorf("ipdb ipv4 segment start overflows")
	}

	return compiledIPv4Segment{start: previousStart + uint32(delta), regionID: regionID}, nil
}

// readIPv6Segments conditionally reads and validates IPv6 high-64 transition segments.
func (reader *payloadReader) readIPv6Segments(flags uint64, regionCount uint32) ([]compiledIPv6Segment, error) {
	if flags&flagIPv6 == 0 {
		return nil, nil
	}
	count, err := reader.readUvarint("ipv6 segment count")
	if err != nil {
		return nil, err
	}
	segments := make([]compiledIPv6Segment, 0, int(count))
	var previousStart uint64
	for segmentIndex := range count {
		segment, err := reader.readIPv6Segment(segmentIndex, previousStart, regionCount)
		if err != nil {
			return nil, err
		}
		segments = append(segments, segment)
		previousStart = segment.startHi
	}

	return segments, validateDecodedIPv6Segments(segments)
}

// readIPv6Segment reads one delta-encoded IPv6 high-64 segment.
func (reader *payloadReader) readIPv6Segment(segmentIndex uint64, previousStart uint64, regionCount uint32) (compiledIPv6Segment, error) {
	delta, err := reader.readUvarint("ipv6 start delta")
	if err != nil {
		return compiledIPv6Segment{}, err
	}
	regionID, err := reader.readRegionID(regionCount)
	if err != nil {
		return compiledIPv6Segment{}, err
	}
	if segmentIndex == 0 && delta != 0 {
		return compiledIPv6Segment{}, fmt.Errorf("ipdb ipv6 first segment must start at high64 0")
	}
	if delta > ^uint64(0)-previousStart {
		return compiledIPv6Segment{}, fmt.Errorf("ipdb ipv6 segment start overflows")
	}

	return compiledIPv6Segment{startHi: previousStart + delta, regionID: regionID}, nil
}

// readRegionID reads and bounds-checks one region ID.
func (reader *payloadReader) readRegionID(regionCount uint32) (uint32, error) {
	regionID, err := reader.readUvarint("region id")
	if err != nil {
		return 0, err
	}
	if regionID >= uint64(regionCount) {
		return 0, fmt.Errorf("ipdb segment region id out of range")
	}

	return uint32(regionID), nil
}

// validateDecodedIPv4Segments checks the minimal continuity invariants for decoded IPv4 starts.
func validateDecodedIPv4Segments(segments []compiledIPv4Segment) error {
	if len(segments) == 0 {
		return fmt.Errorf("ipdb ipv4 segment count is zero")
	}
	if segments[0].start != 0 {
		return fmt.Errorf("ipdb ipv4 first segment must start at 0")
	}
	for segmentIndex := 1; segmentIndex < len(segments); segmentIndex++ {
		if segments[segmentIndex].start <= segments[segmentIndex-1].start {
			return fmt.Errorf("ipdb ipv4 segments must be strictly increasing")
		}
	}

	return nil
}

// validateDecodedIPv6Segments checks the minimal continuity invariants for decoded IPv6 high-64 starts.
func validateDecodedIPv6Segments(segments []compiledIPv6Segment) error {
	if len(segments) == 0 {
		return fmt.Errorf("ipdb ipv6 segment count is zero")
	}
	if segments[0].startHi != 0 {
		return fmt.Errorf("ipdb ipv6 first segment must start at high64 0")
	}
	for segmentIndex := 1; segmentIndex < len(segments); segmentIndex++ {
		if segments[segmentIndex].startHi <= segments[segmentIndex-1].startHi {
			return fmt.Errorf("ipdb ipv6 segments must be strictly increasing")
		}
	}

	return nil
}
