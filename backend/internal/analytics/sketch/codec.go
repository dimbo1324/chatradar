// The shared reading and writing of the sketches' binary form: little-endian integers and
// unsigned LEB128 varints behind a magic and a version byte.

package sketch

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

var errTruncated = errors.New("the sketch bytes end too early")

func malformed(what string) error { return fmt.Errorf("the sketch is malformed: %s", what) }

type reader struct {
	buf []byte
	pos int
}

func (r *reader) take(count int) ([]byte, error) {
	if count < 0 || count > len(r.buf)-r.pos {
		return nil, errTruncated
	}
	out := r.buf[r.pos : r.pos+count]
	r.pos += count

	return out, nil
}

func (r *reader) byteValue() (byte, error) {
	out, err := r.take(1)
	if err != nil {
		return 0, err
	}

	return out[0], nil
}

func (r *reader) u32() (uint32, error) {
	out, err := r.take(4)
	if err != nil {
		return 0, err
	}

	return binary.LittleEndian.Uint32(out), nil
}

func (r *reader) u64() (uint64, error) {
	out, err := r.take(8)
	if err != nil {
		return 0, err
	}

	return binary.LittleEndian.Uint64(out), nil
}

func (r *reader) varint() (uint64, error) {
	var value uint64
	for shift := 0; shift < 64; shift += 7 {
		next, err := r.byteValue()
		if err != nil {
			return 0, err
		}
		value |= uint64(next&0x7f) << shift
		if next&0x80 == 0 {
			return value, nil
		}
	}

	return 0, malformed("a varint longer than 64 bits")
}

func (r *reader) length() (int, error) {
	value, err := r.varint()
	if err != nil {
		return 0, err
	}
	if value > math.MaxInt {
		return 0, malformed("a length beyond usize")
	}

	return int(value), nil
}

func (r *reader) header(magic, name string, version byte) error {
	found, err := r.take(len(magic))
	if err != nil {
		return err
	}
	if string(found) != magic {
		return fmt.Errorf("the bytes are not a %s sketch", name)
	}
	got, err := r.byteValue()
	if err != nil {
		return err
	}
	if got != version {
		return fmt.Errorf("unsupported sketch version %d", got)
	}

	return nil
}

// The LEB128 form of binary.AppendUvarint is the stored one.
func putVarint(out []byte, value uint64) []byte { return binary.AppendUvarint(out, value) }
