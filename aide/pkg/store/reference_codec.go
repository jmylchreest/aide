package store

import (
	"encoding/binary"
	"encoding/json"
	"errors"

	"github.com/jmylchreest/aide/aide/pkg/code"
)

// A leading non-JSON byte distinguishes compact rows from existing JSON.
// The Bolt key is the ID. Positions are signed varints, followed by five
// length-prefixed strings and a binary timestamp occupying the remaining bytes.
const compactReference byte = 0x81

var errInvalidReference = errors.New("invalid compact code reference")

func encodeReference(ref *code.Reference) ([]byte, error) {
	fields := [...]string{ref.SymbolName, ref.Kind, ref.FilePath, ref.Context, ref.Language}
	size := 32
	for _, s := range fields {
		size += len(s)
	}
	out := make([]byte, 1, size)
	out[0] = compactReference
	out = binary.AppendVarint(out, int64(ref.Line))
	out = binary.AppendVarint(out, int64(ref.Column))
	for _, s := range fields {
		out = binary.AppendUvarint(out, uint64(len(s)))
		out = append(out, s...)
	}
	return ref.CreatedAt.AppendBinary(out)
}

func decodeReference(id string, data []byte, ref *code.Reference) error {
	if len(data) == 0 || data[0] != compactReference {
		return json.Unmarshal(data, ref)
	}
	data = data[1:]
	var row code.Reference
	row.ID = id
	for _, p := range [...]*int{&row.Line, &row.Column} {
		v, n := binary.Varint(data)
		if n <= 0 || int64(int(v)) != v {
			return errInvalidReference
		}
		*p = int(v)
		data = data[n:]
	}
	for _, p := range [...]*string{&row.SymbolName, &row.Kind, &row.FilePath, &row.Context, &row.Language} {
		size, n := binary.Uvarint(data)
		if n <= 0 || size > uint64(len(data)-n) {
			return errInvalidReference
		}
		data = data[n:]
		*p = string(data[:size])
		data = data[size:]
	}
	if err := row.CreatedAt.UnmarshalBinary(data); err != nil {
		return err
	}
	*ref = row
	return nil
}
