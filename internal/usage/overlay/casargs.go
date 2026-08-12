package overlay

type snapshotReplaceRequest struct {
	path     string
	target   fileSnapshot
	expected fileSnapshot
	limit    int64
	verify   func() error
}

type snapshotCASRequest struct {
	path      string
	live      fileSnapshot
	target    fileSnapshot
	alternate fileSnapshot
}
