package ipv4

import "sort"

// DefaultBucketBits is the default number of high-order bits used for bucket selection.
const DefaultBucketBits = 16

// maxBucketBits caps bucket allocation to avoid accidental multi-gigabyte indexes.
const maxBucketBits = 24

// smallBucketLinearThreshold keeps tiny buckets on linear scan, which is faster than binary search.
const smallBucketLinearThreshold = 8

// Bucket stores IPv4 ranges in a struct-of-arrays layout for cache-friendly lookup.
type Bucket struct {
	starts []uint32
	ends   []uint32
	values []uint32
}

// Index is a read-mostly IPv4 range index. It is safe for concurrent lookup after Build.
type Index struct {
	k       uint
	shift   uint
	buckets []Bucket
}

// NewIndex creates an IPv4 index. Invalid bucket sizes fall back to DefaultBucketBits.
func NewIndex(k ...uint) *Index {
	bits := uint(DefaultBucketBits)
	if len(k) > 0 && k[0] > 0 && k[0] <= maxBucketBits {
		bits = k[0]
	}

	return &Index{
		k:       bits,
		shift:   32 - bits,
		buckets: make([]Bucket, 1<<bits),
	}
}

// Add inserts an inclusive IPv4 range into the index, splitting it across buckets as needed.
func (idx *Index) Add(start, end, value uint32) {
	if start > end {
		return
	}

	for start <= end {
		bucketID := start >> idx.shift
		bucketEnd := ((bucketID + 1) << idx.shift) - 1
		if bucketEnd > end {
			bucketEnd = end
		}

		bucket := &idx.buckets[bucketID]
		bucket.starts = append(bucket.starts, start)
		bucket.ends = append(bucket.ends, bucketEnd)
		bucket.values = append(bucket.values, value)

		if bucketEnd == ^uint32(0) {
			break
		}
		start = bucketEnd + 1
	}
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
			return bucket.starts[order[leftIndex]] < bucket.starts[order[rightIndex]]
		})

		idx.compactBucket(bucket, order)
	}
}

// compactBucket rewrites one bucket into sorted, merged ranges.
func (idx *Index) compactBucket(bucket *Bucket, order []int) {
	starts := make([]uint32, 0, len(order))
	ends := make([]uint32, 0, len(order))
	values := make([]uint32, 0, len(order))

	currentStart := bucket.starts[order[0]]
	currentEnd := bucket.ends[order[0]]
	currentValue := bucket.values[order[0]]

	for orderIndex := 1; orderIndex < len(order); orderIndex++ {
		start := bucket.starts[order[orderIndex]]
		end := bucket.ends[order[orderIndex]]
		value := bucket.values[order[orderIndex]]

		if value == currentValue && canMerge(currentEnd, start) {
			if end > currentEnd {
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

// Find returns the value associated with an IPv4 address.
func (idx *Index) Find(ip uint32) (uint32, bool) {
	bucketID := ip >> idx.shift
	bucket := &idx.buckets[bucketID]
	rangeCount := len(bucket.starts)
	if rangeCount == 0 {
		return 0, false
	}

	if rangeCount < smallBucketLinearThreshold {
		for rangeIndex := range rangeCount {
			if ip >= bucket.starts[rangeIndex] && ip <= bucket.ends[rangeIndex] {
				return bucket.values[rangeIndex], true
			}
		}
		return 0, false
	}

	position := findLastStartLE(bucket.starts, ip)
	if position >= 0 && ip <= bucket.ends[position] {
		return bucket.values[position], true
	}

	return 0, false
}

// canMerge reports whether the next range overlaps or directly touches the current range.
func canMerge(currentEnd, nextStart uint32) bool {
	return nextStart <= currentEnd || (currentEnd != ^uint32(0) && nextStart == currentEnd+1)
}

// findLastStartLE returns the last index whose start is less than or equal to ip.
func findLastStartLE(starts []uint32, ip uint32) int {
	leftIndex, rightIndex := 0, len(starts)-1
	position := -1

	for leftIndex <= rightIndex {
		midIndex := (leftIndex + rightIndex) >> 1
		if starts[midIndex] <= ip {
			position = midIndex
			leftIndex = midIndex + 1
			continue
		}
		rightIndex = midIndex - 1
	}

	return position
}
