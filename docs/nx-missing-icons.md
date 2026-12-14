# Add missing NX display icons

This branch extends the existing NUP icon flow to whole, single-application NX 0.2/0.3 archives. The Details card already offers image selection for a missing icon; its existing backend now dispatches by file format. TitleDB, eShop, custom files, crop and paste use the same JPEG conversion. The existing `--fix-nup-icon` option also accepts `.nx` files (alias `--fix-nx-icon`); `--nup-icon FILE` supplies custom artwork.

The native Go editor follows [NXFormat's append protocol](https://github.com/fab918/nxformat/blob/main/docs/SPEC.md), sections 1, 5 and 8. It preserves existing media indexes, all game blocks, snapshot identities, and other catalog fields; when no metadata source exists it selects the highest-version non-DLC snapshot. The new tail is synchronized before the inactive header slot is published and synchronized. Read-back checks the new generation and icon. Existing archive bytes, including abandoned tails, remain intact except for the inactive header page. No nxconvert dependency or decryption keys are needed.

Scope: missing default icons only; existing default and localized icons are preserved. Multi-application archives need a future application selector; split archives must be joined first. Concurrent external writers are not supported. Conversion-time icon insertion and replacing existing NX icons are out of scope.

Verification status: synthetic tests added for no media, existing NACP/localized metadata, preserved game bytes and identities, full verification, repeat/no-op, lost header and re-edit, empty block index, ambiguous application rejection, CLI alias, and custom image and TitleDB jobs. Run the Go tests and optionally set NX_CHECK to the upstream reference reader. No build or tests were run in this change.

## Filesystem paths

Icon editing follows symbolic links to regular archive files using Stat rather than Lstat. The job and writer share the same path classification; directories and other special files remain rejected. The opened file must be regular and match the target identity and size. The existing publication and read-back checks remain in place. The link is not replaced; the icon is added to its target. Regression tests cover linked files and directory rejection. Tests have not been run.
