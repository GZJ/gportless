package cli

import (
	"fmt"
	"io"
	"regexp"
	"runtime"
	"runtime/debug"
	"text/tabwriter"
)

// GoReleaser supplies these values when packaging a release.
var releaseVersion, releaseCommit, buildDate string

// go install module@revision can record a pseudo-version without VCS settings.
var pseudoRevision = regexp.MustCompile(`[-.][0-9]{14}-([0-9a-f]{12})(\+incompatible)?$`)

func printVersion(out io.Writer) error {
	version, commit := releaseVersion, releaseCommit
	var modified, commitTime string
	if info, ok := debug.ReadBuildInfo(); ok {
		if version == "" {
			version = info.Main.Version
		}
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				if commit == "" {
					commit = setting.Value
				}
			case "vcs.modified":
				modified = setting.Value
			case "vcs.time":
				commitTime = setting.Value
			}
		}
	}
	if version == "" || version == "(devel)" {
		version = "devel"
	}
	if commit == "" {
		if match := pseudoRevision.FindStringSubmatch(version); match != nil {
			commit = match[1]
		}
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "gportless", version)
	for _, field := range [][2]string{
		{"Commit", commit}, {"Commit time", commitTime}, {"Modified", modified},
		{"Built", buildDate}, {"Go", runtime.Version()}, {"Platform", runtime.GOOS + "/" + runtime.GOARCH},
	} {
		if field[1] != "" {
			fmt.Fprintf(w, "%s:\t%s\n", field[0], field[1])
		}
	}
	return w.Flush()
}
