package nxpack

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image/jpeg"
	"io"
	"os"

	"github.com/dtrunk90/switch-library-manager-web/switchfs"
)

// NX 0.2/0.3 on-disk layout used by the append-only editor.
// The shared packer keeps these format constants private.
const (
	slot          = 4096
	headerSize    = 256
	catalogHeader = 128
	appSize       = 80
	mediaHeader   = 32
	mediaRecord   = 64
	blockSize     = 24
	absent        = 0xffffffff
)

var le = binary.LittleEndian
var castagnoli = crc32.MakeTable(crc32.Castagnoli)

func align(n, to uint64) uint64 {
	return (n + to - 1) / to * to
}

// CheckIconPath checks the resolved path without reading or modifying archive data.
// A symbolic link to a single archive is not a split archive.
func CheckIconPath(path string) error {
	_, err := iconPathInfo(path)
	return err
}

func iconPathInfo(path string) (os.FileInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, errors.New("the .nx path is a directory; join its parts first if it is a split archive")
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("cannot add an icon to this .nx file type (mode %s)", info.Mode())
	}
	return info, nil
}

// SetMissingIcon adds an application display icon to a whole, single-application
// NX 0.2/0.3 archive. It never changes a native file or an existing media reference.
// NXFormat's append protocol (SPEC.md, sections 1, 5 and 8) keeps the selected
// generation mounted and readable while the new tail is written. Like the
// reference editor, this requires that no other writer edit the archive concurrently.
func SetMissingIcon(ctx context.Context, path string, icon []byte) (bool, error) {
	if len(icon) > 32<<20 {
		return false, errors.New("the .nx icon is too large")
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(icon))
	if err != nil || config.Width != 256 || config.Height != 256 {
		return false, errors.New("an NX icon must be a 256×256 JPEG")
	}
	info, err := iconPathInfo(path)
	if err != nil {
		return false, err
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return false, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return false, err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(info, opened) || info.Size() != opened.Size() {
		return false, errors.New("the .nx changed while it was opened")
	}
	before, err := switchfs.ReadNx(path)
	if err != nil {
		return false, err
	}
	if len(before.Applications) != 1 {
		return false, errors.New("adding an icon requires a .nx with exactly one application")
	}
	if existing, _ := before.Icon(); len(existing) != 0 {
		return false, nil
	}
	if before.Generation == ^uint64(0) {
		return false, errors.New("the .nx edit generation is exhausted")
	}
	pages := make([]byte, 2*slot)
	if _, err := f.ReadAt(pages, 0); err != nil {
		return false, err
	}
	// ReadNx validates both slots and their metadata digests, including fallback.
	// Locate the slot it selected; prefer A when both are identical at generation 0.
	selected := -1
	for _, at := range []int{0, slot} {
		h := pages[at : at+headerSize]
		if string(h[:4]) == "NXAR" && int(le.Uint16(h[6:])) == before.MinorVersion &&
			le.Uint64(h[216:]) == before.Generation &&
			crc32.Checksum(h[:252], castagnoli) == le.Uint32(h[252:]) &&
			bytes.Equal(pages[at+headerSize:at+slot], make([]byte, slot-headerSize)) {
			// The discovery reader may reject a same-generation page for reasons
			// beyond its CRC. Never risk overwriting the actual active slot.
			if selected >= 0 {
				if !bytes.Equal(pages[selected:selected+slot], pages[at:at+slot]) {
					return false, errors.New("the .nx header slots disagree at the selected generation")
				}
				continue
			}
			selected = at
		}
	}
	if selected < 0 {
		return false, errors.New("the selected .nx header changed")
	}
	h := bytes.Clone(pages[selected : selected+headerSize])
	oldEnd := le.Uint64(h[16:])
	oldCat, catSize := le.Uint64(h[24:]), le.Uint64(h[32:])
	oldMedia, mediaSize := le.Uint64(h[40:]), le.Uint64(h[48:])
	oldManifest, manifestSize := le.Uint64(h[72:]), le.Uint64(h[80:])
	oldIndex, blocks := le.Uint64(h[88:]), le.Uint64(h[96:])
	oldIntegrity, integritySize := le.Uint64(h[104:]), le.Uint64(h[112:])
	physical := uint64(opened.Size())
	dataOffset, dataSize := le.Uint64(h[56:]), le.Uint64(h[64:])
	firstTail := oldCat
	if mediaSize != 0 {
		firstTail = oldMedia
	}
	if (blocks == 0 && (dataOffset != 0 || dataSize != 0)) || (blocks != 0 && (dataOffset != 2*slot || dataSize == 0 || firstTail < dataOffset || dataSize > firstTail-dataOffset)) {
		return false, errors.New("the .nx data and metadata ranges overlap or are invalid")
	}
	inRange := func(at, size uint64) bool {
		return at >= 2*slot && at <= oldEnd && size <= oldEnd-at
	}
	if oldEnd > physical || catSize < catalogHeader || catSize > 16<<20 ||
		!inRange(oldCat, catSize) || !inRange(oldManifest, manifestSize) ||
		oldManifest != align(oldCat+catSize, 16) ||
		(mediaSize != 0 && (!inRange(oldMedia, mediaSize) || oldCat != align(oldMedia+mediaSize, 16))) ||
		(mediaSize == 0 && oldMedia != 0) {
		return false, errors.New("the .nx metadata tail is not in the expected layout")
	}
	if blocks == 0 {
		if oldIndex != 0 || oldIntegrity != 0 || integritySize != 0 || oldEnd != oldManifest+manifestSize {
			return false, errors.New("the .nx has an invalid empty block index")
		}
	} else if blocks > 1<<32 || !inRange(oldIndex, blocks*blockSize) ||
		!inRange(oldIntegrity, integritySize) || oldIndex != align(oldManifest+manifestSize, 16) ||
		oldIntegrity != align(oldIndex+blocks*blockSize, 16) || oldEnd != oldIntegrity+integritySize {
		return false, errors.New("the .nx block index is not in the expected layout")
	}
	catalog := make([]byte, catSize)
	if _, err := f.ReadAt(catalog, int64(oldCat)); err != nil {
		return false, err
	}
	digest := sha256.Sum256(catalog)
	if !bytes.Equal(digest[:], h[120:152]) || string(catalog[:4]) != "NXCT" || le.Uint32(catalog[20:]) != 1 {
		return false, errors.New("the .nx catalog changed")
	}
	appAt := le.Uint64(catalog[48:])
	if appAt > catSize || appSize > catSize-appAt {
		return false, errors.New("the .nx application row is out of bounds")
	}
	appRow := catalog[appAt : appAt+appSize]
	app := before.Applications[0]
	if le.Uint64(appRow) != app.Id || int(appRow[8]) != app.Platform || le.Uint32(appRow[44:]) != absent {
		return false, errors.New("the .nx application metadata changed")
	}
	// A display icon needs an explicit non-DLC metadata source. Keep the selected
	// one, or choose the highest-version non-DLC snapshot when no metadata existed.
	if app.MetadataSnapshot < 0 {
		chosen := -1
		for i, s := range app.Snapshots {
			if s.Type != switchfs.NxSnapshotDlc && (chosen < 0 || s.Version >= app.Snapshots[chosen].Version) {
				chosen = i
			}
		}
		if chosen < 0 {
			return false, errors.New("the .nx has no non-DLC snapshot to carry the icon")
		}
		le.PutUint32(appRow[68:], le.Uint32(appRow[20:])+uint32(chosen))
	}

	// Append a media record, keeping every existing media index and payload intact.
	// Only their relative payload offsets shift by the size of the new record.
	media, count, payload, err := iconMediaTable(f, oldMedia, mediaSize, icon)
	if err != nil {
		return false, err
	}
	le.PutUint32(appRow[44:], count)
	newMediaSize := le.Uint64(media[8:])
	start := align(physical, 16)
	newCat := align(start+newMediaSize, 16)
	newManifest := align(newCat+catSize, 16)
	newEnd := newManifest+(oldEnd-oldManifest)
	if newEnd < newManifest || newEnd > 1<<63-1 {
		return false, errors.New("the .nx would be too large")
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if _, err := f.WriteAt(media, int64(start)); err != nil {
		return false, err
	}
	// Hash every retained media payload, including ones the discovery reader does
	// not expose (history, NPDM, opaque media). Do not allocate the entire media area.
	buffer := make([]byte, 1<<20)
	for i := uint32(0); i < count; i++ {
		row := media[mediaHeader+int(i)*mediaRecord:]
		at, size := le.Uint64(row[20:]), le.Uint64(row[4:])
		hash := sha256.New()
		if err := copyIconRange(ctx, f, oldMedia+at-mediaRecord, start+at, size, hash, buffer); err != nil {
			return false, err
		}
		if !bytes.Equal(hash.Sum(nil), row[28:60]) {
			return false, errors.New("an existing .nx media payload is damaged")
		}
	}
	// Gaps between new writes are zero-filled by extension past the physical EOF.
	if _, err := f.WriteAt(icon, int64(start+payload)); err != nil {
		return false, err
	}
	if _, err := f.WriteAt(catalog, int64(newCat)); err != nil {
		return false, err
	}
	// The unchanged remainder of the tail is copied verbatim, not reconstructed.
	// Its relative alignments and manifest/index hashes are consequently identical.
	if err := copyIconRange(ctx, f, oldManifest, newManifest, oldEnd-oldManifest, nil, buffer); err != nil {
		return false, err
	}
	if err := f.Sync(); err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	// Do not publish over another writer's header, or a path replaced in the meantime.
	check := make([]byte, len(pages))
	if _, err := f.ReadAt(check, 0); err != nil {
		return false, err
	}
	now, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	if !bytes.Equal(check, pages) || !os.SameFile(opened, now) || uint64(now.Size()) != newEnd {
		return false, errors.New("the .nx changed during the edit")
	}

	le.PutUint64(h[16:], newEnd)
	le.PutUint64(h[24:], newCat)
	le.PutUint64(h[40:], start)
	le.PutUint64(h[48:], newMediaSize)
	le.PutUint64(h[72:], newManifest)
	if blocks != 0 {
		le.PutUint64(h[88:], newManifest+(oldIndex-oldManifest))
		le.PutUint64(h[104:], newManifest+(oldIntegrity-oldManifest))
	}
	digest = sha256.Sum256(catalog)
	copy(h[120:152], digest[:])
	le.PutUint64(h[216:], before.Generation+1)
	le.PutUint32(h[252:], crc32.Checksum(h[:252], castagnoli))
	page := make([]byte, slot)
	copy(page, h)
	inactive := slot-selected
	restore := func(cause error) (bool, error) {
		// The selected slot was never touched. Retain appended bytes even on error:
		// a reader may already have mounted the newly published generation.
		_, writeErr := f.WriteAt(pages[inactive:inactive+slot], int64(inactive))
		syncErr := f.Sync()
		return false, errors.Join(cause, writeErr, syncErr)
	}
	if _, err := f.WriteAt(page, int64(inactive)); err != nil {
		return restore(err)
	}
	if err := f.Sync(); err != nil {
		return restore(err)
	}
	after, err := switchfs.ReadNx(path)
	if err == nil {
		got, iconErr := after.Icon()
		if iconErr != nil || !bytes.Equal(got, icon) || after.Generation != before.Generation+1 || len(after.Applications) != 1 || after.Applications[0].Id != app.Id {
			err = errors.New("the new .nx icon did not read back")
		}
	}
	if err != nil {
		return restore(fmt.Errorf("the .nx edit could not be verified: %w", err))
	}
	return true, nil
}

// iconMediaTable makes a new media header and record table only, with the appended
// icon's relative payload offset. Existing records retain their original indexes.
func iconMediaTable(f *os.File, old, size uint64, icon []byte) ([]byte, uint32, uint64, error) {
	var count uint32
	var records []byte
	end := uint64(mediaHeader)
	if size != 0 {
		header := make([]byte, mediaHeader)
		if size < mediaHeader || size > 4<<30 {
			return nil, 0, 0, errors.New("the .nx media region is too large or invalid")
		}
		if _, err := f.ReadAt(header, int64(old)); err != nil {
			return nil, 0, 0, err
		}
		count = le.Uint32(header[16:])
		end = uint64(mediaHeader)+uint64(count)*mediaRecord
		if string(header[:4]) != "NXMD" || le.Uint16(header[4:]) != 1 ||
			le.Uint16(header[6:]) != mediaHeader || le.Uint64(header[8:]) != size ||
			count == 0 || count >= 65535 || le.Uint16(header[20:]) != mediaRecord ||
			le.Uint16(header[22:]) != 0 || le.Uint32(header[24:]) != mediaHeader ||
			uint64(le.Uint32(header[28:])) != end || end > size {
			return nil, 0, 0, errors.New("the .nx media table is invalid or full")
		}
		records = make([]byte, uint64(count)*mediaRecord)
		if _, err := f.ReadAt(records, int64(old+mediaHeader)); err != nil {
			return nil, 0, 0, err
		}
		for i := uint32(0); i < count; i++ {
			row := records[int(i)*mediaRecord:]
			at, stored := le.Uint64(row[20:]), le.Uint64(row[4:])
			if at != align(end, 16) || at > size || stored == 0 || stored > 64<<20 ||
				stored > size-at || le.Uint64(row[12:]) != stored || row[2] != 0 || row[3] != 0 ||
				le.Uint32(row[60:]) != 0 {
				return nil, 0, 0, errors.New("an existing .nx media record is invalid")
			}
			end = at+stored
			le.PutUint64(row[20:], at+mediaRecord)
		}
		if end != size {
			return nil, 0, 0, errors.New("the .nx media region has an unexpected end")
		}
	}
	payload := align(end+mediaRecord, 16)
	total := payload+uint64(len(icon))
	if total > 4<<30 {
		return nil, 0, 0, errors.New("the .nx media region would be too large")
	}
	media := make([]byte, mediaHeader+int(count+1)*mediaRecord)
	copy(media, "NXMD")
	le.PutUint16(media[4:], 1)
	le.PutUint16(media[6:], mediaHeader)
	le.PutUint64(media[8:], total)
	le.PutUint32(media[16:], count+1)
	le.PutUint16(media[20:], mediaRecord)
	le.PutUint32(media[24:], mediaHeader)
	le.PutUint32(media[28:], uint32(len(media)))
	copy(media[mediaHeader:], records)
	row := media[mediaHeader+int(count)*mediaRecord:]
	le.PutUint16(row, 2)
	le.PutUint64(row[4:], uint64(len(icon)))
	le.PutUint64(row[12:], uint64(len(icon)))
	le.PutUint64(row[20:], payload)
	sum := sha256.Sum256(icon)
	copy(row[28:], sum[:])
	return media, count, payload, nil
}

func copyIconRange(ctx context.Context, f *os.File, from, to, size uint64, hash io.Writer, buf []byte) error {
	for size != 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		part := buf[:min(uint64(len(buf)), size)]
		if _, err := f.ReadAt(part, int64(from)); err != nil {
			return err
		}
		if hash != nil {
			if _, err := hash.Write(part); err != nil {
				return err
			}
		}
		if _, err := f.WriteAt(part, int64(to)); err != nil {
			return err
		}
		n := uint64(len(part))
		from, to, size = from+n, to+n, size-n
	}
	return nil
}
