package telemetry

import (
	"runtime/debug"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
)

// CI sets these with -ldflags, for example
//
//	-X github.com/ncolesummers/showrunner/internal/platform/telemetry.commit=<sha>
//
// A build that CI did not make leaves them empty.
var (
	version       string
	commit        string
	changeID      string
	repositoryURL string
	pipelineRunID string
)

// build describes the binary: what was built, and from which commit and PR.
type build struct {
	version       string
	commit        string
	changeID      string
	repositoryURL string
	pipelineRunID string
}

// stamped is the build that the -ldflags variables describe.
var stamped = build{
	version:       version,
	commit:        commit,
	changeID:      changeID,
	repositoryURL: repositoryURL,
	pipelineRunID: pipelineRunID,
}

// attributes returns the resource attributes for the build. Where CI stamped
// no version or commit, it falls back to what the Go toolchain recorded in
// info, which may be nil. An empty value sets no attribute.
func (b build) attributes(info *debug.BuildInfo) []attribute.KeyValue {
	if info != nil {
		if b.version == "" {
			b.version = info.Main.Version
		}
		if b.commit == "" {
			b.commit = cleanRevision(info)
		}
	}
	fields := []struct {
		attr  func(string) attribute.KeyValue
		value string
	}{
		{semconv.ServiceVersion, b.version},
		{semconv.VCSRefHeadRevision, b.commit},
		{semconv.VCSChangeID, b.changeID},
		{semconv.VCSRepositoryURLFull, b.repositoryURL},
		{semconv.CICDPipelineRunID, b.pipelineRunID},
	}
	var attrs []attribute.KeyValue
	for _, f := range fields {
		if f.value != "" {
			attrs = append(attrs, f.attr(f.value))
		}
	}
	return attrs
}

// cleanRevision returns the commit the toolchain stamped, or "" when the
// working tree was modified, because then the commit does not match the code.
func cleanRevision(info *debug.BuildInfo) string {
	var revision string
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			revision = s.Value
		case "vcs.modified":
			if s.Value == "true" {
				return ""
			}
		}
	}
	return revision
}
