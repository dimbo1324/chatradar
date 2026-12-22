// Count-Min Sketch with epsilon 0.001 and delta 0.01: an estimate exceeds the true count by at
// most epsilon*N with probability 1-delta, and is never below it. The binary form is stored in
// the sketches table and must not change.

// Package sketch holds the fixed-memory counters of analytics (spec §6.8).
package sketch

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/cespare/xxhash/v2"
)

const (
	epsilon = 0.001
	delta   = 0.01

	cmsMagic   = "HDCM"
	cmsVersion = 1
	maxCells   = 16 * 1024 * 1024
	seedBase   = uint64(0x0cafe5eed5ca1e00)
	seedStep   = uint64(0x9e3779b97f4a7c15)
	modeDense  = 0
	modeSparse = 1
)

func hash64(seed uint64, key []byte) uint64 {
	hasher := xxhash.NewWithSeed(seed)
	_, _ = hasher.Write(key)

	return hasher.Sum64()
}

func addSaturating32(a, b uint32) uint32 {
	if a > math.MaxUint32-b {
		return math.MaxUint32
	}

	return a + b
}

func addSaturating(a, b uint64) uint64 {
	if a > math.MaxUint64-b {
		return math.MaxUint64
	}

	return a + b
}

// CountMin estimates term frequencies.
type CountMin struct {
	width, depth int
	total        uint64
	cells        []uint32
}

// NewCountMin has ceil(e/epsilon) columns and ceil(ln(1/delta)) rows.
func NewCountMin() *CountMin {
	width := int(math.Ceil(math.E / epsilon))
	depth := int(math.Ceil(math.Log(1 / delta)))

	return &CountMin{width: width, depth: depth, cells: make([]uint32, width*depth)}
}

func (c *CountMin) cell(row int, key []byte) int {
	seed := seedBase + uint64(row)*seedStep

	return row*c.width + int(hash64(seed, key)%uint64(c.width))
}

// Add counts a key.
func (c *CountMin) Add(key []byte, count uint32) {
	for row := range c.depth {
		index := c.cell(row, key)
		c.cells[index] = addSaturating32(c.cells[index], count)
	}
	c.total = addSaturating(c.total, uint64(count))
}

// Estimate is never below the true count.
func (c *CountMin) Estimate(key []byte) uint32 {
	lowest := uint32(math.MaxUint32)
	for row := range c.depth {
		lowest = min(lowest, c.cells[c.cell(row, key)])
	}

	return lowest
}

// Merge adds another sketch of the same shape.
func (c *CountMin) Merge(other *CountMin) error {
	if c.width != other.width || c.depth != other.depth {
		return fmt.Errorf("sketch shapes differ: %dx%d against %dx%d",
			c.width, c.depth, other.width, other.depth)
	}
	for index, theirs := range other.cells {
		c.cells[index] = addSaturating32(c.cells[index], theirs)
	}
	c.total = addSaturating(c.total, other.total)

	return nil
}

// Encode writes the sparse form when fewer than half of the cells are used.
func (c *CountMin) Encode() []byte {
	used := 0
	for _, cell := range c.cells {
		if cell != 0 {
			used++
		}
	}
	out := append([]byte(cmsMagic), cmsVersion)
	out = binary.LittleEndian.AppendUint32(out, uint32(c.width))
	out = binary.LittleEndian.AppendUint32(out, uint32(c.depth))
	out = binary.LittleEndian.AppendUint64(out, c.total)
	if used*2 < len(c.cells) {
		out = putVarint(append(out, modeSparse), uint64(used))
		previous := 0
		for index, cell := range c.cells {
			if cell == 0 {
				continue
			}
			out = putVarint(out, uint64(index-previous))
			out = putVarint(out, uint64(cell))
			previous = index
		}

		return out
	}
	out = append(out, modeDense)
	for _, cell := range c.cells {
		out = binary.LittleEndian.AppendUint32(out, cell)
	}

	return out
}

// DecodeCountMin reads Encode's form.
func DecodeCountMin(data []byte) (*CountMin, error) {
	r := &reader{buf: data}
	if err := r.header(cmsMagic, "count-min", cmsVersion); err != nil {
		return nil, err
	}
	width, err := r.u32()
	if err != nil {
		return nil, err
	}
	depth, err := r.u32()
	if err != nil {
		return nil, err
	}
	total, err := r.u64()
	if err != nil {
		return nil, err
	}
	// Each side is bounded first, so the product cannot overflow.
	if width == 0 || depth == 0 || width > maxCells || depth > maxCells || uint64(width)*uint64(depth) > maxCells {
		return nil, malformed("a count-min shape out of range")
	}
	sketch := &CountMin{width: int(width), depth: int(depth), total: total, cells: make([]uint32, int(width)*int(depth))}
	mode, err := r.byteValue()
	if err != nil {
		return nil, err
	}
	switch mode {
	case modeDense:
		for index := range sketch.cells {
			if sketch.cells[index], err = r.u32(); err != nil {
				return nil, err
			}
		}
	case modeSparse:
		err = readSparse(r, len(sketch.cells), func(index int) error {
			value, err := r.varint()
			if err != nil {
				return err
			}
			if value > math.MaxUint32 {
				return malformed("a cell beyond u32")
			}
			sketch.cells[index] = uint32(value)

			return nil
		})
		if err != nil {
			return nil, err
		}
	default:
		return nil, malformed("an unknown count-min mode")
	}

	return sketch, nil
}

// readSparse walks a count and then index steps, each followed by the value that set reads.
func readSparse(r *reader, size int, set func(index int) error) error {
	count, err := r.length()
	if err != nil {
		return err
	}
	index := 0
	for range count {
		step, err := r.length()
		if err != nil {
			return err
		}
		if step >= size-index {
			return malformed("an index out of range")
		}
		index += step
		if err := set(index); err != nil {
			return err
		}
	}

	return nil
}
