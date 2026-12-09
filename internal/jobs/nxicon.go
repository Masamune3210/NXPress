package jobs

import (
	"context"
	"errors"
	"os"

	"github.com/DeLFuS77/NXPress/internal/nxpack"
	"github.com/dtrunk90/switch-library-manager-web/switchfs"
)

// fixNxIcon shares the image sources and crop/size handling of FixNupIcon.
// NX display media are separate from the files of a snapshot.
func fixNxIcon(ctx context.Context, path string, o Options) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("join the parts of the .nx before adding its icon")
	}
	archive, err := switchfs.ReadNx(path)
	if err != nil {
		return "", err
	}
	if len(archive.Applications) != 1 {
		return "", errors.New("adding an icon requires a .nx with exactly one application")
	}
	if o.ReplaceNupIcon {
		return "", errors.New("replacing an existing .nx icon is not supported")
	}
	if existing, _ := archive.Icon(); len(existing) != 0 {
		return "", Skipped(hasIcon)
	}
	icon, from, blurry, err := iconOf(ctx, o, archive.Applications[0].Id)
	if err != nil {
		return "", err
	}
	set, err := nxpack.SetMissingIcon(ctx, path, icon)
	if err != nil {
		return "", err
	}
	if !set {
		return "", Skipped(hasIcon)
	}
	return "it carries " + from + " now, 256×256: the files of the game as they were" + blurry, nil
}
