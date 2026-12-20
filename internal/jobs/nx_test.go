package jobs

import (
	"bytes"
	"context"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dtrunk90/switch-library-manager-web/switchfs/nxpack"
	"github.com/DeLFuS77/NXPress/internal/testnx"
)

func writeNx(t *testing.T) string {
	t.Helper()
	data := testnx.Build(testnx.Game{Id: 0x0100000000010000, Title: "Test Game", Publisher: "Test Publisher", NacpName: "Test Game",
		Snapshots: []testnx.Snapshot{
			{Kind: testnx.Base, Display: "1.0.0"},
			{Kind: testnx.Update, Version: 131072, Display: "1.2.0"},
			{Kind: testnx.Dlc, Addon: 0x0100000000011001},
			{Kind: testnx.Dlc},
		}})
	path := filepath.Join(t.TempDir(), "Test Game.nx")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// Details reads a .nx without keys: its title, its card and its full report.
func TestDetailsOfNx(t *testing.T) {
	path := writeNx(t)
	if NeedsKeys(Options{Info: true, Files: []string{path}}) {
		t.Error("a .nx needs no keys")
	}
	title, err := ReadTitle(path, GameCover)
	if err != nil {
		t.Fatal(err)
	}
	if title.TitleID != "0100000000010000" || title.Name != "Test Game" || title.Container != "NX" || title.Icon == "" || title.Dlcs != 1 {
		t.Errorf("title: %+v", title)
	}
	card, err := NxCard(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(card.Packages) != 4 || card.Icon == nil || card.Packages[1].Type != "UPD" || card.Packages[1].TitleID != "0100000000010800" {
		t.Errorf("card: %+v", card)
	}
	report, err := Report(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Titles: 4", "Update ID:", "0100000000010800", "shown as 1.2.0", "0100000000011001", "in the CNMT", ".nx File Size:", "Format:", "NX 0.2"} {
		if !strings.Contains(report, want) {
			t.Errorf("the report lacks %q:\n%s", want, report)
		}
	}
}

// Missing NX icons use the same custom-image and TitleDB workflows as NUP icons.
func TestFixNxIcon(t *testing.T) {
	const id = 0x0400000000030000
	makeNx := func() string {
		path := filepath.Join(t.TempDir(), "game.nx")
		if _, err := nxpack.Write(t.Context(), path, []nxpack.Game{{ID: id, Platform: 2, Versions: []nxpack.Snapshot{{Kind: nxpack.Base, Program: id}}}}, nxpack.Options{Workers: 1}, nil); err != nil {
			t.Fatal(err)
		}
		return path
	}
	var asked uint64
	useLookup(t, func(ctx context.Context, id uint64) ([]byte, error) {
		asked = id
		return pngOf(t, 512, 300, color.White), nil
	})
	path := makeNx()
	o, err := ParseOptions([]string{"--fix-nx-icon", path})
	if err != nil {
		t.Fatal(err)
	}
	if err := o.Check(); err != nil || o.Action() != "fixicon" {
		t.Fatalf("CLI alias: %v, %s", err, o.Action())
	}
	if failures := RunJobs(t.Context(), o, &recording{}); failures != 0 || asked != id {
		t.Fatalf("lookup: %d failures, title %016X", failures, asked)
	}
	card, err := NxCard(path)
	if err != nil || len(card.Icon) == 0 {
		t.Fatalf("no card icon: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := FixNupIcon(t.Context(), path, Options{}); !IsSkipped(err) {
		t.Fatalf("existing icon was not skipped: %v", err)
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(got, after) {
		t.Fatal("existing archive changed")
	}
	asked = 0
	custom := filepath.Join(t.TempDir(), "cover.png")
	if err := os.WriteFile(custom, pngOf(t, 100, 100, color.Black), 0o644); err != nil {
		t.Fatal(err)
	}
	path = makeNx()
	note, err := FixNupIcon(t.Context(), path, Options{NupIcon: custom})
	if err != nil || asked != 0 || !strings.Contains(note, "the image given") {
		t.Fatalf("custom image: %q, %v, lookup %016X", note, err, asked)
	}
	card, err = NxCard(path)
	if err != nil || len(card.Icon) == 0 {
		t.Fatalf("no custom card icon: %v", err)
	}
}

// Any other work leaves a .nx as it is, and says why.
func TestOtherWorksLeaveNx(t *testing.T) {
	path := writeNx(t)
	for _, action := range []string{"rename", "split", "compress", "tonx"} {
		_, _, err := doJob(t.Context(), action, path, Options{}, 1, &recording{})
		if err == nil || !strings.Contains(err.Error(), "leaves .nx files") {
			t.Errorf("%s: %v", action, err)
		}
	}
}

func TestFixNxIconThroughFileLink(t *testing.T) {
	const id = 0x0400000000030000
	dir := t.TempDir()
	path := filepath.Join(dir, "game.nx")
	if _, err := nxpack.Write(t.Context(), path, []nxpack.Game{{ID: id, Platform: 2, Versions: []nxpack.Snapshot{{Kind: nxpack.Base, Program: id}}}}, nxpack.Options{Workers: 1}, nil); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "linked.nx")
	if err := os.Symlink(path, link); err != nil {
		t.Skipf("file links unavailable: %v", err)
	}
	cover := filepath.Join(dir, "cover.png")
	if err := os.WriteFile(cover, pngOf(t, 256, 256, color.Black), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := FixNupIcon(t.Context(), link, Options{NupIcon: cover}); err != nil {
		t.Fatal(err)
	}
	card, err := NxCard(path)
	if err != nil || len(card.Icon) == 0 {
		t.Fatalf("target has no icon: %v", err)
	}
}
