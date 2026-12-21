package spx

import (
	"bytes"
	"hash/crc32"
	"testing"
)

func crcOf(b []byte) uint32 { return crc32.ChecksumIEEE(b) }

// FuzzReader feeds truncated and random input to the reader. It must return
// an error or a result, never panic or allocate without bound, and whatever
// it accepts must survive Append unchanged.
func FuzzReader(f *testing.F) {
	w := NewWriter(Header{Kind: KindHead, LastBatch: 5})
	_ = w.AppendFrame(StreamDir, [][]byte{{1, 2, 3}})
	_ = w.AppendFrame(StreamState, [][]byte{bytes.Repeat([]byte("state"), 100)})
	_ = w.AppendFrame(StreamEvt, [][]byte{[]byte("a"), []byte("bb"), {}})

	valid := w.Bytes()

	f.Add(valid)
	f.Add(valid[:len(valid)/2])
	f.Add(valid[:HeaderSize])
	f.Add([]byte("SPX1"))
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		total := 0

		_, err := ForEachRecord(data, nil, func(_ Stream, rec []byte) error {
			total += len(rec)

			return nil
		})
		if err != nil {
			return
		}

		if total > MaxPayloadSize*16 {
			t.Fatalf("decoded %d bytes from %d input bytes", total, len(data))
		}

		appended, err := Append(data, nil, 1)
		if err != nil {
			t.Fatalf("readable object rejected by Append: %v", err)
		}

		if !bytes.Equal(appended[HeaderSize:], data[HeaderSize:]) {
			t.Fatal("Append changed existing frames")
		}
	})
}
