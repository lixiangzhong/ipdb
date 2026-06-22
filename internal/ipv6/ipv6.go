package ipv6

import "sort"

// DefaultBucketBits is the default number of high-order bits used for bucket selection.
const DefaultBucketBits = 12

// maxBucketBits caps bucket allocation to avoid accidental multi-gigabyte indexes.
const maxBucketBits = 20

// smallBucketLinearThreshold keeps tiny buckets on linear scan, which is faster than binary search.
const smallBucketLinearThreshold = 8

// Addr stores a 128-bit IPv6 address as two unsigned 64-bit words.
type Addr struct {
	Hi uint64
	Lo uint64
}

// Bucket stores IPv6 ranges in a struct-of-arrays layout for cache-friendly lookup.
type Bucket struct {
	starts []Addr
	ends   []Addr
	values []uint32
}

// Index is a read-mostly IPv6 range index. It is safe for concurrent lookup after Build.
type Index struct {
	k       uint
	buckets []Bucket
}

// NewIndex creates an IPv6 index. Invalid bucket sizes fall back to DefaultBucketBits.
func NewIndex(k ...uint) *Index {
	bits := uint(DefaultBucketBits)
	if len(k) > 0 && k[0] > 0 && k[0] <= maxBucketBits {
		bits = k[0]
	}

	return &Index{
		k:       bits,
		buckets: make([]Bucket, 1<<bits),
	}
}

// Less reports whether left is numerically smaller than right.
func Less(left, right Addr) bool {
	if left.Hi != right.Hi {
		return left.Hi < right.Hi
	}
	return left.Lo < right.Lo
}

// Add inserts an inclusive IPv6 range into the index, splitting it across buckets as needed.
func (idx *Index) Add(start, end Addr, value uint32) {
	if Less(end, start) {
		return
	}

	idx.splitRange(start, end, func(bucketID uint32, bucketStart, bucketEnd Addr) {
		bucket := &idx.buckets[bucketID]
		bucket.starts = append(bucket.starts, bucketStart)
		bucket.ends = append(bucket.ends, bucketEnd)
		bucket.values = append(bucket.values, value)
	})
}

// Build sorts and merges same-value ranges in every bucket. The index should be treated as read-only afterward.
func (idx *Index) Build() {
	for bucketIndex := range idx.buckets {
		bucket := &idx.buckets[bucketIndex]
		rangeCount := len(bucket.starts)
		if rangeCount == 0 {
			continue
		}

		order := make([]int, rangeCount)
		for orderIndex := range order {
			order[orderIndex] = orderIndex
		}

		sort.Slice(order, func(leftIndex, rightIndex int) bool {
			return Less(bucket.starts[order[leftIndex]], bucket.starts[order[rightIndex]])
		})

		idx.compactBucket(bucket, order)
	}
}

// Find returns the value associated with an IPv6 address.
func (idx *Index) Find(ip Addr) (uint32, bool) {
	bucketID := idx.bucket(ip)
	bucket := &idx.buckets[bucketID]
	rangeCount := len(bucket.starts)
	if rangeCount == 0 {
		return 0, false
	}

	if rangeCount < smallBucketLinearThreshold {
		for rangeIndex := range rangeCount {
			if !Less(ip, bucket.starts[rangeIndex]) && !Less(bucket.ends[rangeIndex], ip) {
				return bucket.values[rangeIndex], true
			}
		}
		return 0, false
	}

	position := findLastStartLE(bucket.starts, ip)
	if position >= 0 && !Less(bucket.ends[position], ip) {
		return bucket.values[position], true
	}

	return 0, false
}

// bucket returns the high-k-bit bucket ID for an IPv6 address.
func (idx *Index) bucket(ip Addr) uint32 {
	if idx.k <= 64 {
		return uint32(ip.Hi >> (64 - idx.k))
	}

	shift := idx.k - 64
	return uint32((ip.Hi << shift) | (ip.Lo >> (64 - shift)))
}

// splitRange calls fn for each bucket-local segment of an inclusive IPv6 range.
func (idx *Index) splitRange(start, end Addr, fn func(bucketID uint32, bucketStart, bucketEnd Addr)) {
	for {
		bucketID := idx.bucket(start)
		bucketEnd := idx.bucketEnd(start)
		if Less(end, bucketEnd) {
			bucketEnd = end
		}

		fn(bucketID, start, bucketEnd)

		if bucketEnd == end {
			break
		}
		start = next(bucketEnd)
	}
}

// bucketEnd returns the last address covered by the bucket containing ip.
func (idx *Index) bucketEnd(ip Addr) Addr {
	if idx.k <= 64 {
		maskBits := 64 - idx.k
		hi := (ip.Hi >> maskBits) << maskBits
		hi |= (uint64(1) << maskBits) - 1
		return Addr{Hi: hi, Lo: ^uint64(0)}
	}

	maskBits := 128 - idx.k
	lo := (ip.Lo >> maskBits) << maskBits
	lo |= (uint64(1) << maskBits) - 1
	return Addr{Hi: ip.Hi, Lo: lo}
}

// compactBucket rewrites one bucket into sorted, merged ranges.
func (idx *Index) compactBucket(bucket *Bucket, order []int) {
	starts := make([]Addr, 0, len(order))
	ends := make([]Addr, 0, len(order))
	values := make([]uint32, 0, len(order))

	currentStart := bucket.starts[order[0]]
	currentEnd := bucket.ends[order[0]]
	currentValue := bucket.values[order[0]]

	for orderIndex := 1; orderIndex < len(order); orderIndex++ {
		start := bucket.starts[order[orderIndex]]
		end := bucket.ends[order[orderIndex]]
		value := bucket.values[order[orderIndex]]

		if value == currentValue && canMerge(currentEnd, start) {
			if Less(currentEnd, end) {
				currentEnd = end
			}
			continue
		}

		starts = append(starts, currentStart)
		ends = append(ends, currentEnd)
		values = append(values, currentValue)
		currentStart, currentEnd, currentValue = start, end, value
	}

	bucket.starts = append(starts, currentStart)
	bucket.ends = append(ends, currentEnd)
	bucket.values = append(values, currentValue)
}

// canMerge reports whether the next range overlaps or directly touches the current range.
func canMerge(currentEnd, nextStart Addr) bool {
	return !Less(currentEnd, nextStart) || (currentEnd != maxAddr() && next(currentEnd) == nextStart)
}

// findLastStartLE returns the last index whose start is less than or equal to ip.
func findLastStartLE(starts []Addr, ip Addr) int {
	leftIndex, rightIndex := 0, len(starts)-1
	position := -1

	for leftIndex <= rightIndex {
		midIndex := (leftIndex + rightIndex) >> 1
		if !Less(ip, starts[midIndex]) {
			position = midIndex
			leftIndex = midIndex + 1
			continue
		}
		rightIndex = midIndex - 1
	}

	return position
}

// next returns the next IPv6 address after ip.
func next(ip Addr) Addr {
	ip.Lo++
	if ip.Lo == 0 {
		ip.Hi++
	}
	return ip
}

// maxAddr returns the largest possible IPv6 address.
func maxAddr() Addr {
	return Addr{Hi: ^uint64(0), Lo: ^uint64(0)}
}
