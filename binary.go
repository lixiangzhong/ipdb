package ipdb

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"os"

	"github.com/lixiangzhong/ipdb/internal/ipv4"
	"github.com/lixiangzhong/ipdb/internal/ipv6"
)

// Dedicated file constants for IPDB v1.
const (
	fileVersion byte   = 1
	flagIPv4    uint64 = 1 << 0
	flagIPv6    uint64 = 1 << 1
	knownFlags  uint64 = flagIPv4 | flagIPv6
)

// Fixed binary markers and integer sizes used by the file header.
const (
	headerCRCSize = 4
	maxHeaderByte = 10
)

// fileMagic identifies the dedicated IPDB binary format.
var fileMagic = [4]byte{'I', 'P', 'D', 'B'}

// crc32cTable is the Castagnoli table used for payload integrity checks.
var crc32cTable = crc32.MakeTable(crc32.Castagnoli)

// compiledIPv4Segment stores one ownership transition in full IPv4 space.
type compiledIPv4Segment struct {
	start    uint32
	regionID uint32
}

// compiledIPv6Segment stores one ownership transition in IPv6 high-64 space.
type compiledIPv6Segment struct {
	startHi  uint64
	regionID uint32
}

// CompileCSV compiles CSV input into the dedicated gzip-compressed IPDB v1 format.
func CompileCSV(writer io.Writer, reader io.Reader, metadata string) error {
	builder, err := parseCSV(reader)
	if err != nil {
		return err
	}

	compiled, err := compileCSVBuilder(builder)
	if err != nil {
		return err
	}

	payload, err := encodePayload(compiled.flags, builder.regions, compiled.ipv4Segments, compiled.ipv6Segments, metadata)
	if err != nil {
		return err
	}

	return writeFile(writer, compiled.flags, payload)
}

// Load reads a dedicated IPDB file and builds an immutable in-memory DB.
func Load(reader io.Reader) (*DB, error) {
	decoded, err := readFile(reader)
	if err != nil {
		return nil, err
	}

	db, err := decodePayload(decoded.flags, decoded.payload)
	if err != nil {
		return nil, err
	}
	return db, nil
}

// Open opens path as a dedicated IPDB file and builds an immutable in-memory DB.
func Open(path string) (*DB, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	return Load(file)
}

// ReadMetadata reads the metadata string from a dedicated IPDB file.
func ReadMetadata(reader io.Reader) (string, error) {
	db, err := Load(reader)
	if err != nil {
		return "", err
	}
	return db.Metadata(), nil
}

// compiledCSV contains compact continuous segments and file flags inferred from CSV input.
type compiledCSV struct {
	flags        uint64
	ipv4Segments []compiledIPv4Segment
	ipv6Segments []compiledIPv6Segment
}

// compileCSVBuilder validates full-space continuity and compacts ownership transition segments.
func compileCSVBuilder(builder *csvBuilder) (compiledCSV, error) {
	var compiled compiledCSV
	if len(builder.ipv4Ranges) > 0 {
		segments, err := compileIPv4Segments(builder.ipv4Ranges)
		if err != nil {
			return compiledCSV{}, err
		}
		compiled.flags |= flagIPv4
		compiled.ipv4Segments = segments
	}
	if len(builder.ipv6Ranges) > 0 {
		segments, err := compileIPv6Segments(builder.ipv6Ranges)
		if err != nil {
			return compiledCSV{}, err
		}
		compiled.flags |= flagIPv6
		compiled.ipv6Segments = segments
	}
	if compiled.flags == 0 {
		return compiledCSV{}, fmt.Errorf("csv contains no IPv4 or IPv6 ranges")
	}

	return compiled, nil
}

// compileIPv4Segments validates full IPv4 coverage and merges adjacent same-region ranges.
func compileIPv4Segments(ranges []csvRowRange) ([]compiledIPv4Segment, error) {
	sortIPv4Ranges(ranges)
	segments := make([]compiledIPv4Segment, 0, len(ranges))
	var expectedStart uint32
	var coveredMax bool

	for _, rowRange := range ranges {
		if rowRange.start4 != expectedStart {
			return nil, fmt.Errorf("line %d: IPv4 range must start at %s", rowRange.line, ipv4String(expectedStart))
		}
		if len(segments) == 0 || segments[len(segments)-1].regionID != rowRange.regionID {
			segments = append(segments, compiledIPv4Segment{start: rowRange.start4, regionID: rowRange.regionID})
		}
		if rowRange.end4 == ^uint32(0) {
			coveredMax = true
			continue
		}
		expectedStart = rowRange.end4 + 1
	}
	if !coveredMax {
		return nil, fmt.Errorf("IPv4 ranges must cover through 255.255.255.255")
	}

	return segments, nil
}

// compileIPv6Segments validates full high-64 IPv6 coverage and merges adjacent same-region ranges.
func compileIPv6Segments(ranges []csvRowRange) ([]compiledIPv6Segment, error) {
	sortIPv6Ranges(ranges)
	segments := make([]compiledIPv6Segment, 0, len(ranges))
	var expectedStartHi uint64
	var coveredMax bool

	for _, rowRange := range ranges {
		if err := validateIPv6Hi64Range(rowRange); err != nil {
			return nil, err
		}
		if rowRange.start6.Hi != expectedStartHi {
			return nil, fmt.Errorf("line %d: IPv6 range must start at high64 %d", rowRange.line, expectedStartHi)
		}
		if len(segments) == 0 || segments[len(segments)-1].regionID != rowRange.regionID {
			segments = append(segments, compiledIPv6Segment{startHi: rowRange.start6.Hi, regionID: rowRange.regionID})
		}
		if rowRange.end6.Hi == ^uint64(0) {
			coveredMax = true
			continue
		}
		expectedStartHi = rowRange.end6.Hi + 1
	}
	if !coveredMax {
		return nil, fmt.Errorf("IPv6 ranges must cover through high64 max")
	}

	return segments, nil
}

// validateIPv6Hi64Range enforces the v1 /64-only IPv6 file format.
func validateIPv6Hi64Range(rowRange csvRowRange) error {
	if rowRange.start6.Lo != 0 {
		return fmt.Errorf("line %d: IPv6 start_ip must be /64 aligned", rowRange.line)
	}
	if rowRange.end6.Lo != ^uint64(0) {
		return fmt.Errorf("line %d: IPv6 end_ip must end at /64 boundary", rowRange.line)
	}
	return nil
}

// ipv4String formats a uint32 IPv4 address for continuity errors.
func ipv4String(value uint32) string {
	return fmt.Sprintf("%d.%d.%d.%d", byte(value>>24), byte(value>>16), byte(value>>8), byte(value))
}

// decodedFile contains a verified uncompressed payload and its header flags.
type decodedFile struct {
	flags   uint64
	payload []byte
}

// writeFile writes the fixed v1 header and gzip-compressed payload.
func writeFile(writer io.Writer, flags uint64, payload []byte) error {
	compressedPayload, err := gzipPayload(payload)
	if err != nil {
		return err
	}

	header := make([]byte, 0, len(fileMagic)+1+maxHeaderByte+maxHeaderByte+headerCRCSize)
	header = append(header, fileMagic[:]...)
	header = append(header, fileVersion)
	header = binary.AppendUvarint(header, flags)
	header = binary.AppendUvarint(header, uint64(len(payload)))
	header = binary.LittleEndian.AppendUint32(header, crc32.Checksum(payload, crc32cTable))

	if _, err := writer.Write(header); err != nil {
		return err
	}
	_, err = writer.Write(compressedPayload)
	return err
}

// readFile reads, decompresses, and verifies an IPDB v1 file.
func readFile(reader io.Reader) (decodedFile, error) {
	data, err := io.ReadAll(reader)
	if err != nil {
		return decodedFile{}, err
	}
	header, compressedPayload, err := parseHeader(data)
	if err != nil {
		return decodedFile{}, err
	}
	payload, err := gunzipPayload(compressedPayload)
	if err != nil {
		return decodedFile{}, err
	}
	if uint64(len(payload)) != header.uncompressedSize {
		return decodedFile{}, fmt.Errorf("ipdb payload size mismatch")
	}
	if crc32.Checksum(payload, crc32cTable) != header.payloadCRC32C {
		return decodedFile{}, fmt.Errorf("ipdb payload checksum mismatch")
	}

	return decodedFile{flags: header.flags, payload: payload}, nil
}

// fileHeader stores parsed header fields before payload verification.
type fileHeader struct {
	flags            uint64
	uncompressedSize uint64
	payloadCRC32C    uint32
}

// parseHeader parses the fixed prefix and varint fields from a complete file.
func parseHeader(data []byte) (fileHeader, []byte, error) {
	var header fileHeader
	if len(data) < len(fileMagic)+1+headerCRCSize {
		return header, nil, fmt.Errorf("ipdb file too short")
	}
	if !bytes.Equal(data[:len(fileMagic)], fileMagic[:]) {
		return header, nil, fmt.Errorf("invalid ipdb magic")
	}
	offset := len(fileMagic)
	if data[offset] != fileVersion {
		return header, nil, fmt.Errorf("unsupported ipdb version %d", data[offset])
	}
	offset++

	var err error
	header.flags, offset, err = readHeaderUvarint(data, offset, "flags")
	if err != nil {
		return header, nil, err
	}
	if header.flags&^knownFlags != 0 {
		return header, nil, fmt.Errorf("unknown ipdb flags")
	}
	if header.flags == 0 {
		return header, nil, fmt.Errorf("ipdb file contains no IP families")
	}
	header.uncompressedSize, offset, err = readHeaderUvarint(data, offset, "uncompressed size")
	if err != nil {
		return header, nil, err
	}
	if len(data)-offset < headerCRCSize {
		return header, nil, fmt.Errorf("ipdb header missing checksum")
	}

	header.payloadCRC32C = binary.LittleEndian.Uint32(data[offset : offset+headerCRCSize])
	return header, data[offset+headerCRCSize:], nil
}

// readHeaderUvarint reads one uvarint from the header and returns the new byte offset.
func readHeaderUvarint(data []byte, offset int, name string) (uint64, int, error) {
	value, bytesRead := binary.Uvarint(data[offset:])
	if bytesRead <= 0 {
		return 0, offset, fmt.Errorf("invalid ipdb header %s", name)
	}
	return value, offset + bytesRead, nil
}

// gzipPayload compresses payload with the standard-library gzip writer.
func gzipPayload(payload []byte) ([]byte, error) {
	var compressed bytes.Buffer
	gzipWriter := gzip.NewWriter(&compressed)
	if _, err := gzipWriter.Write(payload); err != nil {
		return nil, err
	}
	if err := gzipWriter.Close(); err != nil {
		return nil, err
	}

	return compressed.Bytes(), nil
}

// gunzipPayload decompresses a gzip payload into memory.
func gunzipPayload(payload []byte) ([]byte, error) {
	gzipReader, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	defer gzipReader.Close()

	return io.ReadAll(gzipReader)
}

// buildDBFromSegments constructs the current in-memory indexes from decoded compact segments.
func buildDBFromSegments(metadata string, regions []Region, ipv4Segments []compiledIPv4Segment, ipv6Segments []compiledIPv6Segment) *DB {
	return &DB{
		metadata: metadata,
		regions:  regions,
		ipv4:     buildIPv4Index(ipv4Segments),
		ipv6:     buildIPv6Index(ipv6Segments),
	}
}

// buildIPv4Index expands compact IPv4 transition segments into inclusive ranges.
func buildIPv4Index(segments []compiledIPv4Segment) *ipv4.Index {
	if len(segments) == 0 {
		return nil
	}
	index := ipv4.NewIndex()
	for segmentIndex, segment := range segments {
		end := ^uint32(0)
		if segmentIndex+1 < len(segments) {
			end = segments[segmentIndex+1].start - 1
		}
		index.Add(segment.start, end, segment.regionID)
	}
	index.Build()
	return index
}

// buildIPv6Index expands compact high-64 IPv6 transition segments into inclusive 128-bit ranges.
func buildIPv6Index(segments []compiledIPv6Segment) *ipv6.Index {
	if len(segments) == 0 {
		return nil
	}
	index := ipv6.NewIndex()
	for segmentIndex, segment := range segments {
		endHi := ^uint64(0)
		if segmentIndex+1 < len(segments) {
			endHi = segments[segmentIndex+1].startHi - 1
		}
		index.Add(ipv6.Addr{Hi: segment.startHi, Lo: 0}, ipv6.Addr{Hi: endHi, Lo: ^uint64(0)}, segment.regionID)
	}
	index.Build()
	return index
}
