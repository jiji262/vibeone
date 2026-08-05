package buildinfo

import "strings"

const (
	ReleaseRepo    = "jiji262/cursorhub"
	UpdateBaseURL  = "https://github.com/jiji262/cursorhub/releases/latest/download/"
	ReleasePageURL = "https://github.com/jiji262/cursorhub/releases"
)

// Version is injected at build time from build/config.yml.
var Version = "0.0.0"

func CurrentVersion() string {
	version := strings.TrimSpace(strings.TrimPrefix(Version, "v"))
	if version == "" {
		return "0.0.0"
	}
	return version
}

func ReleaseTag() string {
	return "v" + CurrentVersion()
}
