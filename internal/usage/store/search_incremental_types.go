package store

import "time"

const maxSearchIndexJobPage = 128

// SearchIndexJob identifies one immutable byte range and its search owner.
type SearchIndexJob struct {
	OriginID    string
	ArtifactID  string
	MediaType   string
	StartOffset int64
	EndOffset   int64
	EntityType  string
	EntityID    string
	Revision    int64
	Attempts    int
	LastError   string
	UpdatedAt   time.Time
}

// SearchIndexJobQuery bounds one durable queue read.
type SearchIndexJobQuery struct {
	ArtifactIDs []string
	Limit       int
}

// SearchIndexDocument is one bounded part extracted from an origin.
type SearchIndexDocument struct {
	Field         string
	Text          string
	SourceOrdinal int64
}

type searchIndexOrigin struct {
	ID            string
	SourceKind    string
	SourceID      string
	SourceOrdinal int64
	ArtifactID    string
	MediaType     string
	StartOffset   int64
	EndOffset     int64
	EntityType    string
	EntityID      string
}
