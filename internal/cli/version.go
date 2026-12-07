package cli

import (
	"encoding/json"
	"fmt"
	"runtime"
	"runtime/debug"
)

// Version is the release version. The alexa main package sets it from its
// own version variable, which a release build sets with
// -ldflags "-X main.version=v1.2.3". When it is empty the module version
// from the build info is used.
var Version string

// versionInfo is what alexa version prints.
type versionInfo struct {
	Version  string `json:"version"`
	Commit   string `json:"commit"`
	Date     string `json:"date"`
	Dirty    bool   `json:"dirty"`
	Go       string `json:"go"`
	Platform string `json:"platform"`
}

// buildVersionInfo combines the ldflags version with the build info. The
// ldflags version wins; bi may be nil.
func buildVersionInfo(ldflags string, bi *debug.BuildInfo) versionInfo {
	v := versionInfo{Version: ldflags, Go: runtime.Version(), Platform: runtime.GOOS + "/" + runtime.GOARCH}
	if bi == nil {
		if v.Version == "" {
			v.Version = "unknown"
		}
		return v
	}
	if v.Version == "" {
		v.Version = bi.Main.Version
	}
	if v.Version == "" {
		v.Version = "(devel)"
	}
	if bi.GoVersion != "" {
		v.Go = bi.GoVersion
	}
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			v.Commit = s.Value
			if len(v.Commit) > 7 {
				v.Commit = v.Commit[:7]
			}
		case "vcs.time":
			v.Date = s.Value
		case "vcs.modified":
			v.Dirty = s.Value == "true"
		}
	}
	return v
}

func (v versionInfo) String() string {
	commit := v.Commit
	if commit == "" {
		commit = "unknown commit"
	}
	if v.Dirty {
		commit += "+dirty"
	}
	date := v.Date
	if date == "" {
		date = "unknown date"
	}
	return fmt.Sprintf("alexa %s (%s, %s, %s, %s)", v.Version, commit, date, v.Go, v.Platform)
}

func runVersion(a *app, _ []string) error {
	bi, _ := debug.ReadBuildInfo()
	v := buildVersionInfo(Version, bi)
	if a.opts.json {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		return a.printJSON(b)
	}
	fmt.Fprintln(a.stdout, v)
	return nil
}
