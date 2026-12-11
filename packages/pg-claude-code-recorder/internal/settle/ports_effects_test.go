package settle

import "context"

// The real ArchiveWriter adapter has no WriteArchive yet: it must have the
// other three methods.
var _ interface {
	NewGeneration(FileRow, string) error
	ReplaceCopy(FileRow, int, string) error
	WriteCloneManifest(context.Context, SettledCommit) error
} = (*storeArchiveWriter)(nil)
