package logicapps

// Python's sorted(), min() and max(), comparing in the order Python compares. The order
// of the comparisons decides which pair an error names when two values cannot be ordered
// ("'<' not supported between instances of 'str' and 'int'"), and where a NaN, which
// orders with nothing, ends up. So sorted() is CPython's own sort (its listobject.c),
// step for step: a run found, short runs filled out by binary insertion, and runs merged
// by galloping, in the order its powersort merges them.

// entry is one item being sorted: the key it is ordered by, and the item itself.
type entry struct{ key, item any }

// run is a sorted stretch of the items waiting to be merged.
type run struct{ base, length, power int }

const (
	gallopFrom  = 7  // MIN_GALLOP
	longestFill = 64 // MAX_MINRUN
)

// sorter is one sort under way. A comparison that fails stops it by a panic carrying the
// fault, which sorted recovers: the half-sorted items are thrown away, as Python throws
// away the copy it was sorting.
type sorter struct {
	items     []entry
	pending   []run
	minGallop int
}

// sortFault carries a failed comparison out of a sort.
type sortFault struct{ err error }

// sorted is sorted(items), or sorted(items, key=lambda item: item[key]) when keyed: a new
// list, with equal items in the order they came.
func sorted(items []any, key any, keyed bool) (found *list, err error) {
	entries := make([]entry, len(items))
	for index, item := range items {
		entries[index] = entry{key: item, item: item}
		if keyed {
			if entries[index].key, err = subscript(item, key); err != nil {
				return nil, err
			}
		}
	}
	defer func() {
		fault := recover()
		if fault == nil {
			return
		}
		failed, ok := fault.(sortFault)
		if !ok {
			panic(fault)
		}
		found, err = nil, failed.err
	}()
	(&sorter{items: entries, minGallop: gallopFrom}).sort()
	result := make([]any, len(entries))
	for index, held := range entries {
		result[index] = held.item
	}
	return newList(result), nil
}

// less is first < second, as the sort asks it.
func (s *sorter) less(first, second any) bool {
	result, err := ordered("<", first, second)
	if err != nil {
		panic(sortFault{err})
	}
	return result
}

func (s *sorter) sort() {
	remaining := len(s.items)
	if remaining < 2 {
		return
	}
	minRun := shortestRun(remaining)
	low := 0
	for remaining > 0 {
		count := s.countRun(low, remaining)
		if count < minRun {
			force := min(remaining, minRun)
			s.binarySort(low, force, count)
			count = force
		}
		s.foundRun(count)
		s.pending = append(s.pending, run{base: low, length: count})
		low += count
		remaining -= count
	}
	s.collapse()
}

// shortestRun is the shortest run the sort merges, for n items: n when n is under 64, else
// a number from 32 to 64 that leaves n over it at or just under a power of two.
func shortestRun(n int) int {
	carry := 0
	for n >= longestFill {
		carry |= n & 1
		n >>= 1
	}
	return n + carry
}

func reverseEntries(entries []entry) {
	for left, right := 0, len(entries)-1; left < right; left, right = left+1, right-1 {
		entries[left], entries[right] = entries[right], entries[left]
	}
}

// countRun is the length of the run starting at base, among the remaining items: rising,
// or strictly falling, in which case it is turned round to rise.
func (s *sorter) countRun(base, remaining int) int {
	low := s.items[base:]
	n := 1
	for ; n < remaining; n++ {
		if s.less(low[n].key, low[n-1].key) {
			break
		}
	}
	if n == remaining {
		return n
	}
	if n > 1 {
		if s.less(low[0].key, low[n-1].key) {
			return n
		}
		reverseEntries(low[:n])
	}
	n++
	equals := 0
	reverseEquals := func() {
		if equals > 0 {
			equals++
			reverseEntries(low[n-equals : n])
			equals = 0
		}
	}
	for ; n < remaining; n++ {
		if s.less(low[n].key, low[n-1].key) {
			reverseEquals()
		} else {
			if s.less(low[n-1].key, low[n].key) {
				break
			}
			equals++
		}
	}
	reverseEquals()
	reverseEntries(low[:n])
	for ; n < remaining; n++ {
		if s.less(low[n].key, low[n-1].key) {
			break
		}
	}
	return n
}

// binarySort sorts the n items from base, the first sortedSoFar of them sorted already,
// by binary insertion.
func (s *sorter) binarySort(base, n, sortedSoFar int) {
	items := s.items[base : base+n]
	if sortedSoFar == 0 {
		sortedSoFar++
	}
	for ; sortedSoFar < n; sortedSoFar++ {
		left, right := 0, sortedSoFar
		pivot := items[sortedSoFar]
		for left < right {
			middle := (left + right) >> 1
			if s.less(pivot.key, items[middle].key) {
				right = middle
			} else {
				left = middle + 1
			}
		}
		copy(items[left+1:sortedSoFar+1], items[left:sortedSoFar])
		items[left] = pivot
	}
}

// gallopLeft is where key belongs in sorted, left of any equal to it, searched outwards
// from hint.
func (s *sorter) gallopLeft(key any, sorted []entry, hint int) int {
	n := len(sorted)
	last, offset := 0, 1
	if s.less(sorted[hint].key, key) {
		furthest := n - hint
		for offset < furthest {
			if !s.less(sorted[hint+offset].key, key) {
				break
			}
			last = offset
			offset = offset<<1 + 1
		}
		offset = min(offset, furthest)
		last += hint
		offset += hint
	} else {
		furthest := hint + 1
		for offset < furthest {
			if s.less(sorted[hint-offset].key, key) {
				break
			}
			last = offset
			offset = offset<<1 + 1
		}
		offset = min(offset, furthest)
		last, offset = hint-offset, hint-last
	}
	last++
	for last < offset {
		middle := last + (offset-last)>>1
		if s.less(sorted[middle].key, key) {
			last = middle + 1
		} else {
			offset = middle
		}
	}
	return offset
}

// gallopRight is where key belongs in sorted, right of any equal to it, searched outwards
// from hint.
func (s *sorter) gallopRight(key any, sorted []entry, hint int) int {
	n := len(sorted)
	last, offset := 0, 1
	if s.less(key, sorted[hint].key) {
		furthest := hint + 1
		for offset < furthest {
			if !s.less(key, sorted[hint-offset].key) {
				break
			}
			last = offset
			offset = offset<<1 + 1
		}
		offset = min(offset, furthest)
		last, offset = hint-offset, hint-last
	} else {
		furthest := n - hint
		for offset < furthest {
			if s.less(key, sorted[hint+offset].key) {
				break
			}
			last = offset
			offset = offset<<1 + 1
		}
		offset = min(offset, furthest)
		last += hint
		offset += hint
	}
	last++
	for last < offset {
		middle := last + (offset-last)>>1
		if s.less(key, sorted[middle].key) {
			offset = middle
		} else {
			last = middle + 1
		}
	}
	return offset
}

// mergeLow merges the run of na items at a with the run of nb items after it, at b, from
// the left: for when the first run is the shorter.
func (s *sorter) mergeLow(a, na, b, nb int) {
	items := s.items
	held := append([]entry(nil), items[a:a+na]...)
	dest, left := a, 0
	minGallop := s.minGallop
	var taken int

	items[dest] = items[b]
	dest++
	b++
	nb--
	if nb == 0 {
		goto succeed
	}
	if na == 1 {
		goto copyB
	}
	for {
		leftWins, rightWins := 0, 0
		for {
			if s.less(items[b].key, held[left].key) {
				items[dest] = items[b]
				dest++
				b++
				rightWins++
				leftWins = 0
				nb--
				if nb == 0 {
					goto succeed
				}
				if rightWins >= minGallop {
					break
				}
			} else {
				items[dest] = held[left]
				dest++
				left++
				leftWins++
				rightWins = 0
				na--
				if na == 1 {
					goto copyB
				}
				if leftWins >= minGallop {
					break
				}
			}
		}
		minGallop++
		for {
			if minGallop > 1 {
				minGallop--
			}
			s.minGallop = minGallop
			taken = s.gallopRight(items[b].key, held[left:left+na], 0)
			leftWins = taken
			if taken > 0 {
				copy(items[dest:dest+taken], held[left:left+taken])
				dest += taken
				left += taken
				na -= taken
				if na == 1 {
					goto copyB
				}
				if na == 0 {
					goto succeed
				}
			}
			items[dest] = items[b]
			dest++
			b++
			nb--
			if nb == 0 {
				goto succeed
			}
			taken = s.gallopLeft(held[left].key, items[b:b+nb], 0)
			rightWins = taken
			if taken > 0 {
				copy(items[dest:dest+taken], items[b:b+taken])
				dest += taken
				b += taken
				nb -= taken
				if nb == 0 {
					goto succeed
				}
			}
			items[dest] = held[left]
			dest++
			left++
			na--
			if na == 1 {
				goto copyB
			}
			if leftWins < gallopFrom && rightWins < gallopFrom {
				break
			}
		}
		minGallop++
		s.minGallop = minGallop
	}
succeed:
	if na > 0 {
		copy(items[dest:dest+na], held[left:left+na])
	}
	return
copyB:
	copy(items[dest:dest+nb], items[b:b+nb])
	items[dest+nb] = held[left]
}

// mergeHigh merges the run of na items at a with the run of nb items after it, at b, from
// the right: for when the second run is the shorter.
func (s *sorter) mergeHigh(a, na, b, nb int) {
	items := s.items
	held := append([]entry(nil), items[b:b+nb]...)
	dest := b + nb - 1
	base := a
	right := nb - 1
	left := a + na - 1
	minGallop := s.minGallop
	var taken int

	items[dest] = items[left]
	dest--
	left--
	na--
	if na == 0 {
		goto succeed
	}
	if nb == 1 {
		goto copyA
	}
	for {
		leftWins, rightWins := 0, 0
		for {
			if s.less(held[right].key, items[left].key) {
				items[dest] = items[left]
				dest--
				left--
				leftWins++
				rightWins = 0
				na--
				if na == 0 {
					goto succeed
				}
				if leftWins >= minGallop {
					break
				}
			} else {
				items[dest] = held[right]
				dest--
				right--
				rightWins++
				leftWins = 0
				nb--
				if nb == 1 {
					goto copyA
				}
				if rightWins >= minGallop {
					break
				}
			}
		}
		minGallop++
		for {
			if minGallop > 1 {
				minGallop--
			}
			s.minGallop = minGallop
			taken = na - s.gallopRight(held[right].key, items[base:base+na], na-1)
			leftWins = taken
			if taken > 0 {
				dest -= taken
				left -= taken
				copy(items[dest+1:dest+1+taken], items[left+1:left+1+taken])
				na -= taken
				if na == 0 {
					goto succeed
				}
			}
			items[dest] = held[right]
			dest--
			right--
			nb--
			if nb == 1 {
				goto copyA
			}
			taken = nb - s.gallopLeft(items[left].key, held[:nb], nb-1)
			rightWins = taken
			if taken > 0 {
				dest -= taken
				right -= taken
				copy(items[dest+1:dest+1+taken], held[right+1:right+1+taken])
				nb -= taken
				if nb == 1 {
					goto copyA
				}
				if nb == 0 {
					goto succeed
				}
			}
			items[dest] = items[left]
			dest--
			left--
			na--
			if na == 0 {
				goto succeed
			}
			if leftWins < gallopFrom && rightWins < gallopFrom {
				break
			}
		}
		minGallop++
		s.minGallop = minGallop
	}
succeed:
	if nb > 0 {
		copy(items[dest-(nb-1):dest+1], held[:nb])
	}
	return
copyA:
	copy(items[dest+1-na:dest+1], items[left+1-na:left+1])
	dest -= na
	items[dest] = held[right]
}

// mergeAt merges the pending runs at index and index+1.
func (s *sorter) mergeAt(index int) {
	a, na := s.pending[index].base, s.pending[index].length
	b, nb := s.pending[index+1].base, s.pending[index+1].length
	s.pending[index].length = na + nb
	if index == len(s.pending)-3 {
		s.pending[index+1] = s.pending[index+2]
	}
	s.pending = s.pending[:len(s.pending)-1]

	skipped := s.gallopRight(s.items[b].key, s.items[a:a+na], 0)
	a += skipped
	na -= skipped
	if na == 0 {
		return
	}
	nb = s.gallopLeft(s.items[a+na-1].key, s.items[b:b+nb], nb-1)
	if nb <= 0 {
		return
	}
	if na <= nb {
		s.mergeLow(a, na, b, nb)
	} else {
		s.mergeHigh(a, na, b, nb)
	}
}

// power is how deep in the merge tree the boundary between two runs sits: the first run
// starting at start with n1 items, the next with n2, of total items in all.
func power(start, n1, n2, total int) int {
	result := 0
	a := 2*start + n1
	b := a + n1 + n2
	for {
		result++
		if a >= total {
			a -= total
			b -= total
		} else if b >= total {
			break
		}
		a <<= 1
		b <<= 1
	}
	return result
}

// foundRun merges what the next run, of length items, lets be merged, before it is added
// to the pending runs.
func (s *sorter) foundRun(length int) {
	if len(s.pending) == 0 {
		return
	}
	last := s.pending[len(s.pending)-1]
	depth := power(last.base, last.length, length, len(s.items))
	for len(s.pending) > 1 && s.pending[len(s.pending)-2].power > depth {
		s.mergeAt(len(s.pending) - 2)
	}
	s.pending[len(s.pending)-1].power = depth
}

// collapse merges every pending run into one.
func (s *sorter) collapse() {
	for len(s.pending) > 1 {
		index := len(s.pending) - 2
		if index > 0 && s.pending[index-1].length < s.pending[index+1].length {
			index--
		}
		s.mergeAt(index)
	}
}

// extreme is min(items) or max(items): each item compared with the best so far, with <
// for the least and > for the greatest. There is at least one item.
func extreme(operator string, items []any) (any, error) {
	best := items[0]
	for _, item := range items[1:] {
		better, err := ordered(operator, item, best)
		if err != nil {
			return nil, err
		}
		if better {
			best = item
		}
	}
	return best, nil
}
