// Command alexa manages an Amazon Alexa account's devices, room groups and
// routines through the web API the Alexa app uses. Run "alexa --help".
package main

import (
	"os"

	"github.com/itsjeremyjohnson/alexa-cli/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, os.Getenv))
}
