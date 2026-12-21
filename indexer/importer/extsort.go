package importer

import (
	"bufio"
	"bytes"
	"container/heap"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// sorter sorts key/value records that do not fit into memory: it collects
// records up to a memory limit, writes each full buffer to disk as a sorted
// run, and merges the runs when iterated. Records with equal keys come out in
// the order they were added.
type sorter struct {
	dir   string
	name  string
	limit int

	arena   []byte
	entries []sortEntry
	runs    []string
}

type sortEntry struct {
	off    int
	keyLen int
	valLen int
}

func newSorter(dir, name string, memoryLimit int) *sorter {
	return &sorter{dir: dir, name: name, limit: memoryLimit}
}

// Add adds one record. The slices are copied.
func (s *sorter) Add(key, value []byte) error {
	if len(s.arena) > 0 && len(s.arena)+len(key)+len(value) > s.limit {
		if err := s.flush(); err != nil {
			return err
		}
	}

	s.entries = append(s.entries, sortEntry{off: len(s.arena), keyLen: len(key), valLen: len(value)})
	s.arena = append(s.arena, key...)
	s.arena = append(s.arena, value...)

	return nil
}

func (s *sorter) key(e sortEntry) []byte { return s.arena[e.off : e.off+e.keyLen] }

func (s *sorter) value(e sortEntry) []byte {
	return s.arena[e.off+e.keyLen : e.off+e.keyLen+e.valLen]
}

func (s *sorter) sortBuffer() {
	sort.SliceStable(s.entries, func(i, j int) bool {
		return bytes.Compare(s.key(s.entries[i]), s.key(s.entries[j])) < 0
	})
}

func (s *sorter) flush() error {
	s.sortBuffer()

	path := filepath.Join(s.dir, fmt.Sprintf("%s.run%04d", s.name, len(s.runs)))

	file, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("importer: create sort run: %w", err)
	}

	s.runs = append(s.runs, path)

	writer := bufio.NewWriterSize(file, 4<<20)

	var lengths [2 * binary.MaxVarintLen64]byte

	for _, entry := range s.entries {
		n := binary.PutUvarint(lengths[:], uint64(entry.keyLen))
		n += binary.PutUvarint(lengths[n:], uint64(entry.valLen))

		if _, err := writer.Write(lengths[:n]); err != nil {
			_ = file.Close()

			return fmt.Errorf("importer: write sort run: %w", err)
		}

		if _, err := writer.Write(s.arena[entry.off : entry.off+entry.keyLen+entry.valLen]); err != nil {
			_ = file.Close()

			return fmt.Errorf("importer: write sort run: %w", err)
		}
	}

	if err := writer.Flush(); err != nil {
		_ = file.Close()

		return fmt.Errorf("importer: write sort run: %w", err)
	}

	if err := file.Close(); err != nil {
		return fmt.Errorf("importer: close sort run: %w", err)
	}

	s.arena = s.arena[:0]
	s.entries = s.entries[:0]

	return nil
}

// Close removes the sorter's files and frees its memory.
func (s *sorter) Close() {
	for _, path := range s.runs {
		_ = os.Remove(path)
	}

	s.runs = nil
	s.arena = nil
	s.entries = nil
}

type runReader struct {
	index int
	file  *os.File
	br    *bufio.Reader
	key   []byte
	value []byte
}

func (r *runReader) next() error {
	keyLen, err := binary.ReadUvarint(r.br)
	if err != nil {
		return err
	}

	valLen, err := binary.ReadUvarint(r.br)
	if err != nil {
		return fmt.Errorf("importer: sort run is cut off: %w", err)
	}

	r.key = append(r.key[:0], make([]byte, keyLen)...)
	r.value = append(r.value[:0], make([]byte, valLen)...)

	if _, err := io.ReadFull(r.br, r.key); err != nil {
		return fmt.Errorf("importer: sort run is cut off: %w", err)
	}

	if _, err := io.ReadFull(r.br, r.value); err != nil {
		return fmt.Errorf("importer: sort run is cut off: %w", err)
	}

	return nil
}

type runHeap []*runReader

func (h runHeap) Len() int { return len(h) }

func (h runHeap) Less(i, j int) bool {
	if c := bytes.Compare(h[i].key, h[j].key); c != 0 {
		return c < 0
	}

	return h[i].index < h[j].index
}

func (h runHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }

func (h *runHeap) Push(x any) {
	if reader, ok := x.(*runReader); ok {
		*h = append(*h, reader)
	}
}

func (h *runHeap) Pop() any {
	old := *h
	last := old[len(old)-1]
	*h = old[:len(old)-1]

	return last
}

// Iterate calls fn for every record in key order. The slices passed to fn are
// valid only during the call. The sorter is closed afterwards.
func (s *sorter) Iterate(fn func(key, value []byte) error) error {
	defer s.Close()

	if len(s.runs) == 0 {
		s.sortBuffer()

		for _, entry := range s.entries {
			if err := fn(s.key(entry), s.value(entry)); err != nil {
				return err
			}
		}

		return nil
	}

	if len(s.entries) > 0 {
		if err := s.flush(); err != nil {
			return err
		}
	}

	s.arena = nil
	s.entries = nil

	readers := make(runHeap, 0, len(s.runs))

	defer func() {
		for _, reader := range readers {
			_ = reader.file.Close()
		}
	}()

	for i, path := range s.runs {
		file, err := os.Open(path)
		if err != nil {
			return fmt.Errorf("importer: open sort run: %w", err)
		}

		reader := &runReader{index: i, file: file, br: bufio.NewReaderSize(file, 1<<20)}
		readers = append(readers, reader)

		if err := reader.next(); err != nil {
			if errors.Is(err, io.EOF) {
				readers = readers[:len(readers)-1]
				_ = file.Close()

				continue
			}

			return err
		}
	}

	heap.Init(&readers)

	for readers.Len() > 0 {
		top := readers[0]

		if err := fn(top.key, top.value); err != nil {
			return err
		}

		err := top.next()

		switch {
		case err == nil:
			heap.Fix(&readers, 0)
		case errors.Is(err, io.EOF):
			_ = top.file.Close()
			heap.Pop(&readers)
		default:
			return err
		}
	}

	return nil
}
