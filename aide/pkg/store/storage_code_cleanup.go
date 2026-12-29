package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	bolt "go.etcd.io/bbolt"
)

// retireCodeSource owns the reader after a successful Bolt-to-packed switch.
// Keep legacy writers locked out through cleanup wherever the OS allows.
func retireCodeSource(dir string, src CodeLocation, original os.FileInfo, from *CodeStore) (err error) {
	defer func() {
		if from != nil {
			err = errors.Join(err, from.Close())
		}
	}()
	if err = syncStorageDir(dir); err != nil {
		return err
	}
	loc := codeLocation(dir, src.compact, src.backend)
	if src.IsPacked() || src.Index != loc.Index || src.Search != loc.Search || from.db == nil || from.db.Path() != src.Index || !from.db.IsReadOnly() {
		return errors.New("unexpected code source")
	}
	p, err := readProfile(dir, "code")
	if err != nil {
		return err
	}
	if p.Backend != packedIndicis || p.Previous != src.backend || p.PreviousCompact != src.compact {
		return errors.New("code profile changed")
	}
	var pin []byte
	if err = from.db.View(func(tx *bolt.Tx) error {
		return tx.ForEach(func(name []byte, b *bolt.Bucket) error {
			switch string(name) {
			case string(BucketSymbols), string(BucketReferences), string(BucketFileIndex), string(BucketRefIndex),
				string(BucketSymbolsByFile), string(BucketReferencesByFile), string(previousSymbols):
				return nil
			case string(BucketCodeMeta):
				return b.ForEach(func(k, v []byte) error {
					switch string(k) {
					case "schema_version", "search_mapping_hash", "search_dirty":
					case "indicis_pin":
						pin = bytes.Clone(v)
					default:
						return fmt.Errorf("unknown code metadata %q", k)
					}
					if v == nil {
						return fmt.Errorf("unexpected nested code bucket %q", k)
					}
					return nil
				})
			default:
				return fmt.Errorf("unknown Bolt bucket %q", name)
			}
		})
	}); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		// A mapped file cannot be removed on Windows. On any close
		// error leave both the original database and search in place.
		err = from.Close()
		from = nil
		if err != nil {
			return err
		}
	}
	parent := filepath.Dir(src.Index)
	check := func() error {
		if err := requireLocalDir(parent); err != nil {
			return err
		}
		current, err := os.Lstat(src.Index)
		if err != nil {
			return err
		}
		if !current.Mode().IsRegular() || !os.SameFile(original, current) || current.Size() != original.Size() || !current.ModTime().Equal(original.ModTime()) {
			return errors.New("code source changed")
		}
		return nil
	}
	if err = check(); err != nil {
		return err
	}
	// A leftover search index must never appear to belong to a later,
	// independently created Bolt store at this path.
	if src.backend == boltIndicis {
		err = retireBoltIndicisSearch(src.Search, pin)
	} else {
		err = retireBleve(src.Search, "code")
	}
	if err != nil {
		return err
	}
	if err = check(); err != nil {
		return err
	}
	if err = os.Remove(src.Index); err != nil {
		return err
	}
	// Preserve checkout-specific siblings, including older experiments.
	entries, err := os.ReadDir(parent)
	if err != nil || len(entries) != 0 {
		return err
	}
	return os.Remove(parent)
}

// The Bolt+Indicis experiment shares its search directory name with the
// packed backend. Require the actual Bolt-pinned manifest as well as the
// known file layout before removing a nonempty directory.
func retireBoltIndicisSearch(dir string, saved []byte) error {
	if err := requireLocalDir(dir); err != nil {
		return err
	}
	files, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return os.Remove(dir)
	}
	if !knownSearchLayout(dir, true) {
		return errors.New("unrecognized Indicis search layout")
	}
	var pin struct {
		Generation uint64
		Manifest   string
	}
	if json.Unmarshal(saved, &pin) != nil || pin.Generation == 0 {
		return errors.New("no valid Indicis search pin")
	}
	for _, f := range files {
		if f.Name() == derivedMarker {
			b, err := os.ReadFile(filepath.Join(dir, derivedMarker))
			if err != nil || string(b) != "code\n"+filepath.Base(dir) {
				return errors.New("foreign search marker")
			}
		}
		if n, ok := strings.CutPrefix(f.Name(), "commit-"); ok {
			gen, err := strconv.ParseUint(n, 10, 64)
			if err != nil || gen > pin.Generation {
				return errors.New("newer Indicis search found")
			}
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, "commit-"+strconv.FormatUint(pin.Generation, 10)))
	if err != nil {
		return err
	}
	if fmt.Sprintf("%x", sha256.Sum256(b)) != pin.Manifest {
		return errors.New("mismatched Indicis search manifest")
	}
	for _, f := range files {
		if err := os.Remove(filepath.Join(dir, f.Name())); err != nil {
			return err
		}
	}
	return os.Remove(dir)
}
