package nxpack

import (
	"bytes"
	"image"
	"image/jpeg"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/dtrunk90/switch-library-manager-web/switchfs"
	"github.com/dtrunk90/switch-library-manager-web/switchfs/nxpack"
)

func testIcon(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 256, 256)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestSetMissingIcon(t *testing.T) {
	for _, withMedia := range []bool{false, true} {
		name := "without media"
		if withMedia {
			name = "with NACP and localized title"
		}
		t.Run(name, func(t *testing.T) {
			const id = 0x0400000000010000
			base := nxpack.Snapshot{Kind: nxpack.Base, Program: id, Files: files(t, map[string][]byte{"romfs/a": noise(300000, 2)})}
			update := nxpack.Snapshot{Kind: nxpack.Update, Program: id, Version: 65536, Files: base.Files}
			if withMedia {
				base.Title = "Test Game"
				base.Nacp = make([]byte, 0x4000)
				copy(base.Nacp, "Test Game")
				base.Names = map[string]string{"en-us": "Test Game"}
			}
			path := filepath.Join(t.TempDir(), "game.nx")
			if _, err := nxpack.Write(t.Context(), path, []nxpack.Game{{ID: id, Platform: 2, Versions: []nxpack.Snapshot{base, update}}}, nxpack.Options{Workers: 1}, nil); err != nil {
				t.Fatal(err)
			}
			old, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			before, err := switchfs.ReadNx(path)
			if err != nil {
				t.Fatal(err)
			}
			icon := testIcon(t)
			if ok, err := SetMissingIcon(t.Context(), path, icon); err != nil || !ok {
				t.Fatalf("set icon: %v %v", ok, err)
			}
			afterBytes, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(old[:slot], afterBytes[:slot]) || !bytes.Equal(old[2*slot:], afterBytes[2*slot:len(old)]) {
				t.Fatal("previous generation was overwritten")
			}
			after, err := switchfs.ReadNx(path)
			if err != nil {
				t.Fatal(err)
			}
			got, err := after.Icon()
			if err != nil || !bytes.Equal(got, icon) || after.Generation != 1 {
				t.Fatalf("icon or generation did not read back: %v", err)
			}
			a, b := before.Applications[0], after.Applications[0]
			if a.Title != b.Title || a.Names["en-us"] != b.Names["en-us"] || a.Id != b.Id || len(a.Snapshots) != len(b.Snapshots) {
				t.Fatal("application changed")
			}
			wantSource := 1
			if withMedia {
				wantSource = a.MetadataSnapshot
			}
			if b.MetadataSnapshot != wantSource {
				t.Fatalf("metadata source = %d, want %d", b.MetadataSnapshot, wantSource)
			}
			for i, s := range a.Snapshots {
				if s.Identity != b.Snapshots[i].Identity {
					t.Fatal("snapshot identity changed")
				}
			}
			if err := switchfs.VerifyNx(t.Context(), path, nil); err != nil {
				t.Fatal(err)
			}
			referenceCheck(t, path)
			if ok, err := SetMissingIcon(t.Context(), path, icon); err != nil || ok {
				t.Fatalf("second edit should skip: %v %v", ok, err)
			}
			repeated, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(afterBytes, repeated) {
				t.Fatal("skip changed archive")
			}
			// Losing the new header must expose the untouched old generation.
			f, err := os.OpenFile(path, os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			_, err = f.WriteAt(make([]byte, slot), slot)
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
			recovered, err := switchfs.ReadNx(path)
			if err != nil || recovered.Generation != 0 {
				t.Fatalf("old generation not recoverable: %v", err)
			}
			if _, err := recovered.Icon(); err == nil {
				t.Fatal("old generation unexpectedly has an icon")
			}
			// Append beyond physical EOF even when the lost slot left a tail behind.
			if ok, err := SetMissingIcon(t.Context(), path, icon); err != nil || !ok {
				t.Fatalf("edit after lost header: %v %v", ok, err)
			}
			final, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(afterBytes[2*slot:], final[2*slot:len(afterBytes)]) {
				t.Fatal("edit overwrote an abandoned tail")
			}
		})
	}
}

func TestSetMissingIconRejectsAmbiguousApplication(t *testing.T) {
	const id = 0x0400000000010000
	for _, games := range [][]nxpack.Game{
		{{ID: id, Platform: 2, Versions: []nxpack.Snapshot{{Kind: nxpack.Dlc, Addon: id+1}}}},
		{{ID: id, Platform: 2, Versions: []nxpack.Snapshot{{Kind: nxpack.Base, Program: id}}},
			{ID: id+0x2000, Platform: 2, Versions: []nxpack.Snapshot{{Kind: nxpack.Base, Program: id+0x2000}}}},
	} {
		path := filepath.Join(t.TempDir(), "game.nx")
		if _, err := nxpack.Write(t.Context(), path, games, nxpack.Options{Workers: 1}, nil); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := SetMissingIcon(t.Context(), path, testIcon(t)); err == nil || ok {
			t.Fatalf("ambiguous source accepted: %v %v", ok, err)
		}
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatal("rejected archive changed")
		}
	}
}

func TestSetMissingIconNoBlocks(t *testing.T) {
	const id = 0x0400000000020000
	path := filepath.Join(t.TempDir(), "empty.nx")
	if _, err := nxpack.Write(t.Context(), path, []nxpack.Game{{ID: id, Platform: 2, Versions: []nxpack.Snapshot{{Kind: nxpack.Base, Program: id}}}}, nxpack.Options{Workers: 1}, nil); err != nil {
		t.Fatal(err)
	}
	if ok, err := SetMissingIcon(t.Context(), path, testIcon(t)); err != nil || !ok {
		t.Fatalf("empty tree: %v %v", ok, err)
	}
	referenceCheck(t, path)
}

func TestSetMissingIconThroughFileLink(t *testing.T) {
	const id = 0x0400000000020000
	dir := t.TempDir()
	path := filepath.Join(dir, "game.nx")
	if _, err := nxpack.Write(t.Context(), path, []nxpack.Game{{ID: id, Platform: 2, Versions: []nxpack.Snapshot{{Kind: nxpack.Base, Program: id}}}}, nxpack.Options{Workers: 1}, nil); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "linked.nx")
	if err := os.Symlink(path, link); err != nil {
		t.Skipf("file links unavailable: %v", err)
	}
	icon := testIcon(t)
	if ok, err := SetMissingIcon(t.Context(), link, icon); err != nil || !ok {
		t.Fatalf("linked file: %v %v", ok, err)
	}
	archive, err := switchfs.ReadNx(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := archive.Icon(); err != nil || !bytes.Equal(got, icon) {
		t.Fatalf("target icon: %v", err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the link was replaced")
	}
	if err := switchfs.VerifyNx(t.Context(), path, nil); err != nil {
		t.Fatal(err)
	}
}

func TestSetMissingIconRejectsDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "split.nx")
	if err := os.Mkdir(path, 0755); err != nil {
		t.Fatal(err)
	}
	if ok, err := SetMissingIcon(t.Context(), path, testIcon(t)); err == nil || ok {
		t.Fatalf("directory accepted: %v %v", ok, err)
	}
	link := filepath.Join(t.TempDir(), "linked-split.nx")
	if err := os.Symlink(path, link); err != nil {
		t.Skipf("file links unavailable: %v", err)
	}
	if err := CheckIconPath(link); err == nil {
		t.Fatal("directory link accepted")
	}
}

// files writes the files given in a folder and gives them as the files of a version.
func files(t *testing.T, contents map[string][]byte) []nxpack.File {
	t.Helper()
	dir := t.TempDir()
	result := []nxpack.nxpack.File{}
	for path, data := range contents {
		source := filepath.Join(dir, filepath.FromSlash(path))
		os.MkdirAll(filepath.Dir(source), 0o755)
		if err := os.WriteFile(source, data, 0o644); err != nil {
			t.Fatal(err)
		}
		result = append(result, nxpack.File{Path: path, Source: source, Size: int64(len(data))})
	}
	return result
}

// referenceCheck opens and mounts the .nx at path with the reader of the format that the
// emulators ship (nx_reader.hpp), built as the program NX_CHECK names; without it, nothing.
func referenceCheck(t *testing.T, path string) {
	t.Helper()
	check := os.Getenv("NX_CHECK")
	if check == "" {
		return
	}
	if out, err := exec.Command(check, path).CombinedOutput(); err != nil {
		t.Errorf("the reference reader refuses %s: %s", filepath.Base(path), out)
	}
}

func noise(n int, seed int64) []byte {
	data := make([]byte, n)
	rand.New(rand.NewSource(seed)).Read(data)
	return data
}

