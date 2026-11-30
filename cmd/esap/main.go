package main

import (
	"fmt"
	"os"
	"runtime/debug"

	"github.com/EnableSecurity/esap-cli/internal/cli"
)

func main() {
	info, _ := debug.ReadBuildInfo()
	if err := cli.Execute(buildVersion(info), info); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func buildVersion(info *debug.BuildInfo) string {
	if info == nil {
		return "dev"
	}
	version, modified := "", false
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			version = setting.Value
		case "vcs.modified":
			modified = setting.Value == "true"
		}
	}
	if version != "" {
		if modified {
			version += "-dirty"
		}
		return version
	}
	if info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}
