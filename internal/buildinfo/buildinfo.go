// Package buildinfo carries values stamped into the binary at build time.
package buildinfo

// Version is the orchestrator version shown on Settings and compared with a
// manifest's min_version. Override it with
//
//	-ldflags "-X github.com/hutchx86/diy-orchestrator/internal/buildinfo.Version=1.2.3"
//
// A development build keeps "dev", which satisfies every min_version.
var Version = "dev"
