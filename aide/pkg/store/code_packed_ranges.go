//go:build indicis_backend

package store

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/gob"
	"errors"
	"fmt"
	"hash"
	"io"
	"maps"
	"os"
	"slices"
	"time"

	idx "github.com/jmylchreest/indicis/go"
)

// Keep small updates in memory. Above one submission, separate the chunks
// by stable routing root so consecutive checkpoints touch fewer old leaves.
// This ordering is safe only inside the paired publication barrier. Each page
// key has one final edit and the previous pair serves all readers until swap.
const primaryBatchBytes = 5 << 20

type primaryEdit struct {
	Key   idx.Key
	Value []byte // A compressed page is never empty. An empty value deletes it.
}

type rangeFile struct {
	file     *os.File
	buf      *bufio.Writer
	encoder  *gob.Encoder
	checksum hash.Hash
	count    int
}

type rangeFiles map[uint64]*rangeFile

func (parts rangeFiles) append(edit primaryEdit) error {
	root, err := idx.RangeRoot(edit.Key)
	if err != nil {
		return err
	}
	p := parts[root]
	if p == nil {
		f, err := os.CreateTemp("", "aide-primary-*")
		if err != nil {
			return err
		}
		p = &rangeFile{file: f, buf: bufio.NewWriterSize(f, 64<<10), checksum: sha256.New()}
		p.encoder = gob.NewEncoder(io.MultiWriter(p.buf, p.checksum))
		parts[root] = p
	}
	if err := p.encoder.Encode(edit); err != nil {
		return err
	}
	p.count++
	return nil
}

func (parts rangeFiles) close() error {
	var err error
	for root, p := range parts {
		err = errors.Join(err, p.file.Close(), os.Remove(p.file.Name()))
		delete(parts, root)
	}
	return err
}

// The scratch stream is disposable. A failed read, short write or change
// aborts the pair even if the writer has already acknowledged earlier chunks.
func (parts rangeFiles) drain(emit func(primaryEdit) error) (err error) {
	defer func() { err = errors.Join(err, parts.close()) }()
	start := time.Now()
	var total int64
	for _, root := range slices.Sorted(maps.Keys(parts)) {
		p := parts[root]
		if err := p.buf.Flush(); err != nil {
			return err
		}
		size, err := p.file.Seek(0, io.SeekCurrent)
		if err != nil {
			return err
		}
		st, err := p.file.Stat()
		if err != nil {
			return err
		}
		if st.Size() != size {
			return fmt.Errorf("primary range %d has unexpected length", root)
		}
		total += size
		if _, err = p.file.Seek(0, io.SeekStart); err != nil {
			return err
		}
		sum := sha256.New()
		r := gob.NewDecoder(bufio.NewReaderSize(io.TeeReader(p.file, sum), 64<<10))
		for i := 0; i < p.count; i++ {
			var edit primaryEdit
			if err := r.Decode(&edit); err != nil {
				return fmt.Errorf("reading primary range %d: %w", root, err)
			}
			if err := emit(edit); err != nil {
				return err
			}
		}
		if !bytes.Equal(sum.Sum(nil), p.checksum.Sum(nil)) {
			return fmt.Errorf("primary range %d changed during staging", root)
		}
	}
	indicisTrace("primary staging roots=%d bytes=%d drain=%s", len(parts), total, time.Since(start))
	return nil
}

func (d *packedData) queuePage(key idx.Key, value []byte) error {
	edit := primaryEdit{key, value}
	if d.parts != nil {
		return d.parts.append(edit)
	}
	d.buffered = append(d.buffered, edit)
	d.size += 256 + len(key.ID) + len(value)
	if d.size < primaryBatchBytes {
		return nil
	}
	d.parts = make(rangeFiles)
	for _, item := range d.buffered {
		if err := d.parts.append(item); err != nil {
			return err
		}
	}
	d.buffered = nil
	d.size = 0
	return nil
}

func (d *packedData) writePages() error {
	d.size = 0
	emit := func(edit primaryEdit) error {
		key, v := edit.Key, edit.Value
		if len(v) == 0 {
			d.delta.Delete = append(d.delta.Delete, key)
		} else {
			d.delta.Records = append(d.delta.Records, idx.Record{Namespace: key.Namespace, ID: key.ID, Text: "row", Blobs: idx.Blobs{"data": v}})
		}
		d.size += 256 + len(key.ID) + len(v)
		if d.size >= primaryBatchBytes {
			return d.submit()
		}
		return nil
	}
	if d.parts != nil {
		if err := d.parts.drain(emit); err != nil {
			return err
		}
		d.parts = nil
	} else {
		for _, edit := range d.buffered {
			if err := emit(edit); err != nil {
				return err
			}
		}
		d.buffered = nil
	}
	return d.submit()
}
