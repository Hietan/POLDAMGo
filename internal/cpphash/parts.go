package cpphash

// SumParts computes Sum64 over concatenated byte strings with constant
// auxiliary memory. Parts may be empty or share the same underlying data.
func SumParts(parts []string) uint64 {
	var n uint64
	for _, p := range parts {
		n += uint64(len(p))
	}
	var block [blockSize]byte
	cursor := reader{parts: parts}
	if n <= blockSize {
		cursor.fill(block[:n])
		return Sum64(block[:n])
	}
	var tail [blockSize]byte
	suffix(parts, tail[:])
	cursor.fill(block[:])
	st := start(tail[:], n, word(block[:]))
	st.step(block[:])
	for remaining := n - blockSize; remaining > blockSize; remaining -= blockSize {
		cursor.fill(block[:])
		st.step(block[:])
	}
	return st.sum()
}

// suffix fills a window backwards, skipping any empty trailing parts.
func suffix(parts []string, window []byte) {
	for end := len(parts); len(window) > 0; end-- {
		part := parts[end-1]
		count := min(len(part), len(window))
		start := len(window) - count
		copy(window[start:], part[len(part)-count:])
		window = window[:start]
	}
}

type reader struct {
	parts  []string
	offset int
}

// fill reads exactly the requested number of bytes without mutating parts.
func (r *reader) fill(dst []byte) {
	for len(dst) > 0 {
		n := copy(dst, r.parts[0][r.offset:])
		r.offset += n
		dst = dst[n:]
		if r.offset == len(r.parts[0]) {
			r.parts = r.parts[1:]
			r.offset = 0
		}
	}
}
