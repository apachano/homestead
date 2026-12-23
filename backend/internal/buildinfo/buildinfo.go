// Package buildinfo exposes build-time version metadata embedded via ldflags.
package buildinfo

var (
	// Version is the semantic version of the built binary.
	Version = "dev"
	// Commit is the Git commit hash embedded at build time.
	Commit = "unknown"
	// BuildTime is the UTC build timestamp in RFC3339 format.
	BuildTime = "unknown"
)

// Info describes the embedded build metadata returned by -version and API endpoints.
type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildTime string `json:"build_time"`
}

// Current returns a snapshot of the embedded build metadata.
func Current() Info {
	return Info{
		Version:   Version,
		Commit:    Commit,
		BuildTime: BuildTime,
	}
}
