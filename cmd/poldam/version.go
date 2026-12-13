package main

import (
	"fmt"
	"io"
	"runtime/debug"
)

func printVersion(w io.Writer) error {
	version := "devel"
	if info, ok := debug.ReadBuildInfo(); ok {
		if info.Main.Version != "" && info.Main.Version != "(devel)" {
			version = info.Main.Version
		} else {
			for _, setting := range info.Settings {
				if setting.Key == "vcs.revision" {
					version = "devel " + setting.Value[:min(12, len(setting.Value))]
					break
				}
			}
		}
	}
	_, err := fmt.Fprintln(w, "poldam", version)
	return err
}
