package ws

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// ErrTooLarge is returned when a frame's payload length exceeds
// MaxFramePayload.
var ErrTooLarge = errors.New("ws: frame too large")

// maxHeaderSize is the largest fixed frame header: 2 flag/length bytes plus an
// 8-byte extended length plus a 4-byte masking key.
const maxHeaderSize = 14

// readFrame reads one RFC 6455 frame from r.
//
// expectMask selects the direction of the frame: client-to-server frames must
// be masked, server-to-client frames must not be. Frames whose payload length
// exceeds MaxFramePayload are rejected before their body is read.
func readFrame(r *bufio.Reader, expectMask bool) (fin bool, opcode int, payload []byte, err error) {
	var hdr [2]byte
	if _, err = io.ReadFull(r, hdr[:]); err != nil {
		return false, 0, nil, err
	}
	fin = hdr[0]&0x80 != 0
	opcode = int(hdr[0] & 0x0f)
	masked := hdr[1]&0x80 != 0

	if hdr[0]&0x70 != 0 {
		return false, 0, nil, errors.New("ws: reserved bits set in frame header")
	}
	if masked != expectMask {
		if expectMask {
			return false, 0, nil, errors.New("ws: client frames must be masked")
		}
		return false, 0, nil, errors.New("ws: server frames must not be masked")
	}

	n, err := readPayloadLength(r, hdr[1]&0x7f)
	if err != nil {
		return false, 0, nil, err
	}
	if n > MaxFramePayload {
		return false, 0, nil, fmt.Errorf("%w: %d bytes", ErrTooLarge, n)
	}
	if opcode >= 0x8 {
		if !fin {
			return false, 0, nil, errors.New("ws: control frame must not be fragmented")
		}
		if n > 125 {
			return false, 0, nil, errors.New("ws: control frame payload longer than 125 bytes")
		}
	}

	var key []byte
	if masked {
		key = make([]byte, 4)
		if _, err = io.ReadFull(r, key); err != nil {
			return false, 0, nil, err
		}
	}
	payload = make([]byte, n)
	if _, err = io.ReadFull(r, payload); err != nil {
		return false, 0, nil, err
	}
	if masked {
		maskXOR(payload, key)
	}
	return fin, opcode, payload, nil
}

// readPayloadLength decodes the extended payload length that follows a 7-bit
// length marker of 126 (uint16 BE) or 127 (uint64 BE).
func readPayloadLength(r *bufio.Reader, marker byte) (int64, error) {
	switch marker {
	case 126:
		var b [2]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return 0, err
		}
		return int64(binary.BigEndian.Uint16(b[:])), nil
	case 127:
		var b [8]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return 0, err
		}
		v := binary.BigEndian.Uint64(b[:])
		if v > 1<<63-1 {
			return 0, errors.New("ws: payload length has high bit set")
		}
		return int64(v), nil
	default:
		return int64(marker), nil
	}
}

// encodeFrame serializes a single frame. When maskKey is non-nil the payload is
// masked with that 4-byte key (client-to-server); a nil key produces an
// unmasked frame (server-to-client).
func encodeFrame(fin bool, opcode int, payload []byte, maskKey []byte) []byte {
	n := len(payload)
	marker := byte(n)
	if n > 0xffff {
		marker = 127
	} else if n > 125 {
		marker = 126
	}

	b0 := byte(opcode & 0x0f)
	if fin {
		b0 |= 0x80
	}
	b1 := marker
	if maskKey != nil {
		b1 |= 0x80
	}

	out := make([]byte, 0, n+maxHeaderSize)
	out = append(out, b0, b1)
	switch marker {
	case 126:
		out = append(out, byte(n>>8), byte(n))
	case 127:
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], uint64(n))
		out = append(out, b[:]...)
	}
	if maskKey != nil {
		out = append(out, maskKey...)
		body := make([]byte, n)
		copy(body, payload)
		maskXOR(body, maskKey)
		out = append(out, body...)
	} else {
		out = append(out, payload...)
	}
	return out
}

// maskXOR applies the RFC 6455 masking operation in place; it is its own
// inverse, so it both masks and unmasks.
func maskXOR(p, key []byte) {
	for i := range p {
		p[i] ^= key[i%4]
	}
}
