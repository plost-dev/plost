package plost

import "hash/maphash"

// monthIDs assigns dense IDs to exact byte strings. Only the index writer
// accesses this dictionary. Readers retain just the assigned integers.
type monthIDs struct {
	seed  maphash.Seed
	keys  []byte
	ends  []uint32 // exclusive end of each key, in ID order
	slots []uint32 // ID + 1, or zero for an unused slot
}

func (d *monthIDs) count() int { return len(d.ends) }

func (d *monthIDs) key(id uint32) []byte {
	var start uint32
	if id > 0 {
		start = d.ends[id-1]
	}
	return d.keys[start:d.ends[id]]
}

func (d *monthIDs) slot(hash uint64, key string) int {
	mask := len(d.slots) - 1
	i := int(hash) & mask
	for d.slots[i] != 0 && string(d.key(d.slots[i]-1)) != key {
		i = (i + 1) & mask
	}
	return i
}

func (d *monthIDs) grow(budgetUsed *int64) {
	size := max(16, 2*len(d.slots))
	*budgetUsed += int64(size-len(d.slots)) * 4
	d.slots = make([]uint32, size)
	mask := size - 1
	for id := range d.ends {
		i := int(maphash.Bytes(d.seed, d.key(uint32(id)))) & mask
		for d.slots[i] != 0 {
			i = (i + 1) & mask
		}
		d.slots[i] = uint32(id) + 1
	}
}

func (d *monthIDs) intern(key string, budgetUsed *int64) uint32 {
	if len(d.slots) == 0 {
		d.seed = maphash.MakeSeed()
		d.grow(budgetUsed)
	}
	hash := maphash.String(d.seed, key)
	i := d.slot(hash, key)
	if entry := d.slots[i]; entry != 0 {
		return entry - 1
	}
	// Keep at least a quarter of the slots free to limit probe lengths.
	if len(d.ends)+1 > len(d.slots)-len(d.slots)/4 {
		d.grow(budgetUsed)
		i = d.slot(hash, key)
	}
	id := uint32(len(d.ends))
	oldKeys, oldEnds := cap(d.keys), cap(d.ends)
	d.keys = append(d.keys, key...)
	d.ends = append(d.ends, uint32(len(d.keys)))
	d.slots[i] = id + 1
	*budgetUsed += int64(cap(d.keys)-oldKeys) + 4*int64(cap(d.ends)-oldEnds)
	return id
}
