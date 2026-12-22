// HyperLogLog with 2^12 registers (standard error about 1.6 %): distinct authors of a
// chat-day or a topic in 4 KB at most, mergeable by taking register maxima.

package sketch

import (
	"encoding/binary"
	"errors"
	"math"
	"math/bits"
)

const (
	precision  = 12
	registers  = 1 << precision
	hllSeed    = uint64(0x48595045524c4c01)
	hllMagic   = "HDHL"
	hllVersion = 1
)

// HyperLogLog counts distinct keys.
type HyperLogLog struct{ registers []byte }

// NewHyperLogLog is empty.
func NewHyperLogLog() *HyperLogLog { return &HyperLogLog{make([]byte, registers)} }

// Add counts a key.
func (h *HyperLogLog) Add(key []byte) {
	hash := hash64(hllSeed, key)
	index := hash >> (64 - precision)
	rest := hash<<precision | 1<<(precision-1)
	rank := byte(bits.LeadingZeros64(rest)) + 1
	h.registers[index] = max(h.registers[index], rank)
}

// AddInt64 counts an identifier by its little-endian bytes.
func (h *HyperLogLog) AddInt64(key int64) {
	h.Add(binary.LittleEndian.AppendUint64(nil, uint64(key)))
}

// Estimate is the number of distinct keys.
func (h *HyperLogLog) Estimate() uint64 {
	m := float64(registers)
	alpha := 0.7213 / (1.0 + 1.079/m)
	sum, zeros := 0.0, 0
	for _, register := range h.registers {
		sum += math.Ldexp(1, -int(register))
		if register == 0 {
			zeros++
		}
	}
	estimate := alpha * m * m / sum
	if estimate <= 2.5*m && zeros > 0 {
		estimate = m * math.Log(m/float64(zeros))
	}

	return uint64(math.Round(estimate))
}

// Merge takes the maxima.
func (h *HyperLogLog) Merge(other *HyperLogLog) {
	for index, theirs := range other.registers {
		h.registers[index] = max(h.registers[index], theirs)
	}
}

// Encode writes the sparse form when fewer than half of the registers are used.
func (h *HyperLogLog) Encode() []byte {
	used := 0
	for _, register := range h.registers {
		if register != 0 {
			used++
		}
	}
	out := append([]byte(hllMagic), hllVersion, precision)
	if used*2 >= registers {
		return append(append(out, modeDense), h.registers...)
	}
	out = putVarint(append(out, modeSparse), uint64(used))
	previous := 0
	for index, register := range h.registers {
		if register == 0 {
			continue
		}
		out = append(putVarint(out, uint64(index-previous)), register)
		previous = index
	}

	return out
}

// DecodeHyperLogLog reads Encode's form.
func DecodeHyperLogLog(data []byte) (*HyperLogLog, error) {
	r := &reader{buf: data}
	if err := r.header(hllMagic, "hyperloglog", hllVersion); err != nil {
		return nil, err
	}
	found, err := r.byteValue()
	if err != nil {
		return nil, err
	}
	if found != precision {
		return nil, errors.New("sketch shapes differ: another HyperLogLog precision")
	}
	mode, err := r.byteValue()
	if err != nil {
		return nil, err
	}
	sketch := NewHyperLogLog()
	switch mode {
	case modeDense:
		dense, err := r.take(registers)
		if err != nil {
			return nil, err
		}
		copy(sketch.registers, dense)
	case modeSparse:
		err = readSparse(r, registers, func(index int) error {
			value, err := r.byteValue()
			sketch.registers[index] = value

			return err
		})
		if err != nil {
			return nil, err
		}
	default:
		return nil, malformed("an unknown HyperLogLog mode")
	}

	return sketch, nil
}
