package kit

import "runtime/debug"

// modulePath is the import path of this module, as build info records it.
const modulePath = "github.com/vinitu/llm-usage-kit"

// BuildVersion returns the version of the running exporter. ldflags is the value an exporter
// sets at build time (-ldflags "-X main.version=v1.2.3"); when it is empty the version comes
// from the build info of the binary (set by "go install module@version"), else it is "dev".
func BuildVersion(ldflags string) string {
	info, ok := debug.ReadBuildInfo()
	return mainVersion(ldflags, info, ok)
}

func mainVersion(ldflags string, info *debug.BuildInfo, ok bool) string {
	if ldflags != "" {
		return ldflags
	}
	if ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

// kitVersion is the version of this module as recorded in the binary's build info.
func kitVersion() string {
	info, ok := debug.ReadBuildInfo()
	return kitVersionFrom(info, ok)
}

func kitVersionFrom(info *debug.BuildInfo, ok bool) string {
	if !ok {
		return "unknown"
	}
	for _, d := range info.Deps {
		if d.Path == modulePath {
			return d.Version
		}
	}
	if info.Main.Path == modulePath {
		return "devel"
	}
	return "unknown"
}
