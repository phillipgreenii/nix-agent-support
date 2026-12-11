package settle

// The real ArchiveWriter adapter satisfies the whole port, WriteArchive
// included.
var _ ArchiveWriter = (*storeArchiveWriter)(nil)
