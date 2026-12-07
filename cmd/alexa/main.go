// Command alexa manages an Amazon Alexa account's devices, room groups and
// routines through the web API the Alexa app uses. Run "alexa --help".
package main

import (
	"os"

	"github.com/itsjeremyjohnson/alexa-cli/internal/cli"
)

// version is set by release builds with -ldflags "-X main.version=v1.2.3".
// When empty, alexa version reports the module version from the build info.
var version string

func main() {
	cli.Version = version
	os.Exit(cli.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, os.Getenv))
}
